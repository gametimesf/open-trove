// @title Trove API
// @version 1.0
// @description File sharing service. Upload any file, get a shareable link.
// @host localhost:8080
// @BasePath /
// @schemes https http
package main

import (
	"context"
	"log"
	"math/rand/v2"
	"net/http"

	"github.com/gametimesf/open-trove/comments"
	"github.com/gametimesf/open-trove/intake"
	"github.com/gametimesf/open-trove/internal/config"
	"github.com/gametimesf/open-trove/storage"
	"github.com/labstack/echo/v4"
	echoSwagger "github.com/swaggo/echo-swagger"

	_ "github.com/gametimesf/open-trove/docs/swagger"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("loading config: %v", err)
	}

	ctx := context.Background()
	store, err := storage.NewStore(ctx, cfg.Store)
	if err != nil {
		log.Fatalf("initializing storage: %v", err)
	}

	inspector, failMode, err := intake.BuildInspector(cfg)
	if err != nil {
		log.Fatalf("initializing upload intake: %v", err)
	}
	inspector = intake.WithCache(inspector, store)

	commentOptions, err := startSlack(ctx, cfg.Slack, cfg.BaseURL, store)
	if err != nil {
		log.Fatalf("initializing slack: %v", err)
	}

	identity, err := newIdentityResolver(ctx, cfg.Auth, store, store)
	if err != nil {
		log.Fatalf("initializing identity: %v", err)
	}
	log.Printf("identity mode=%s enforce_on=%s cloudflare_access=%t tokens=%t service_accounts=%t", cfg.Auth.Mode, cfg.Auth.EnforceOn, cfg.Auth.CloudflareAccess.Configured(), cfg.Auth.Tokens.Enabled, cfg.Auth.ServiceAccounts.Enabled)

	srv := &server{
		identity:          identity.Resolver,
		tokens:            identity.Tokens,
		serviceAccounts:   identity.ServiceAccounts,
		llmsTxtOverride:   cfg.LLMSTxtOverride,
		llmsTxtAppend:     cfg.LLMSTxtAppend,
		store:             store,
		comments:          comments.NewService(store, commentOptions...),
		baseURL:           cfg.BaseURL,
		intake:            inspector,
		intakeFail:        failMode,
		intakeConcurrency: cfg.Intake.Concurrency,
		intn:              rand.IntN,
		latestClients:     cfg.Clients.Latest,
		uploads: uploadLimits{
			maxBytes:         cfg.Uploads.MaxBytes,
			maxSiteFiles:     cfg.Uploads.MaxSiteFiles,
			maxSiteBytes:     cfg.Uploads.MaxSiteBytes,
			maxSiteFileBytes: cfg.Uploads.MaxSiteFileBytes,
		},
		contentReview: contentReview{
			contactName:  cfg.ContentReview.ContactName,
			contactEmail: cfg.ContentReview.ContactEmail,
		},
	}
	for _, rule := range cfg.ShareURLRules {
		srv.shareURLRules = append(srv.shareURLRules, shareURLRule{
			slugPrefix: rule.SlugPrefix,
			baseURL:    rule.BaseURL,
			pathPrefix: rule.PathPrefix,
		})
	}

	e := echo.New()
	e.HideBanner = true

	registerRoutes(e, srv)

	if err := mountMCP(e); err != nil {
		log.Fatalf("mounting MCP server: %v", err)
	}

	log.Printf("Starting trove on :%s (base URL: %s)", cfg.Port, cfg.BaseURL)
	if err := e.Start(":" + cfg.Port); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func registerRoutes(e *echo.Echo, srv *server) {
	e.Use(requestIdentityMiddleware(srv.identity))

	// Public routes
	e.GET("/healthz", healthHandler)
	e.GET("/favicon.svg", srv.handleFavicon)
	e.GET("/favicon.png", handleFaviconPNG)
	e.GET("/apple-touch-icon.png", handleAppleTouchIcon)
	e.GET("/identity.js", handleUserIdentityJS)
	registerCommentAssets(e)
	registerLLMsTxtRoute(e, srv.llmsTxtOverride, srv.llmsTxtAppend)
	e.GET("/.well-known/agent.json", srv.handleAgentJSON)
	e.GET("/swagger/*", echoSwagger.WrapHandler)
	e.File("/openapi.json", "docs/openapi.json")

	// Artifact comments API.
	e.GET("/api/artifacts/:slug", srv.handleGetArtifact)
	e.GET("/api/artifacts/:slug/comments", srv.handleListComments)
	e.POST("/api/artifacts/:slug/comments", srv.handleCreateComment)
	e.POST("/api/artifacts/:slug/comments/:comment_id/replies", srv.handleReplyComment)
	e.PATCH("/api/artifacts/:slug/comments/:comment_id", srv.handleEditComment)
	e.DELETE("/api/artifacts/:slug/comments/:comment_id", srv.handleDeleteComment)
	e.PATCH("/api/artifacts/:slug/comments/:comment_id/resolution", srv.handleResolveCommentThread)
	e.PUT("/api/artifacts/:slug/preview", srv.handlePutCard)
	e.GET("/api/artifacts/:slug/preview", srv.handleGetCard)
	e.DELETE("/api/artifacts/:slug/preview", srv.handleDeleteCard)

	// Personal access tokens, only when enabled.
	if srv.tokens != nil {
		e.POST("/api/tokens", srv.handleCreateToken)
		e.GET("/api/tokens", srv.handleListTokens)
		e.DELETE("/api/tokens/:id", srv.handleRevokeToken)
	}

	// Service accounts, only when enabled (docs/service-accounts.md).
	if srv.serviceAccounts != nil {
		e.POST("/api/service-accounts", srv.handleCreateServiceAccount)
		e.GET("/api/service-accounts", srv.handleListServiceAccounts)
		e.GET("/api/service-accounts/:name", srv.handleGetServiceAccount)
		e.PATCH("/api/service-accounts/:name", srv.handleUpdateServiceAccount)
		e.DELETE("/api/service-accounts/:name", srv.handleDeleteServiceAccount)
		e.POST("/api/service-accounts/:name/managers", srv.handleAddServiceAccountManager)
		e.DELETE("/api/service-accounts/:name/managers/:email", srv.handleRemoveServiceAccountManager)
		e.POST("/api/service-accounts/:name/tokens", srv.handleCreateServiceAccountToken)
		e.DELETE("/api/service-accounts/:name/tokens/:id", srv.handleRevokeServiceAccountToken)
	}

	// User-tracked routes
	e.GET("/", srv.handleIndex, userIDMiddleware)
	e.POST("/upload", srv.handleUpload, userIDMiddleware)
	e.GET("/mine", srv.handleMine, userIDMiddleware)
	e.DELETE("/delete/:slug", srv.handleDelete)
	e.GET("/:slug/raw", srv.handleRaw)
	e.GET("/:slug", srv.handleView, userIDMiddleware)
	e.GET("/:slug/*", srv.handleSiteAsset, siteNavigationMiddleware)
}

// healthHandler godoc
// @Summary Health check
// @Description Returns service health status
// @Tags health
// @Produce json
// @Success 200 {object} main.HealthResponse
// @Router /healthz [get]
func healthHandler(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
}
