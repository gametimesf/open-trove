package main

import (
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/gametimesf/open-trove/auth"
	"github.com/labstack/echo/v4"
)

type createServiceAccountRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type updateServiceAccountRequest struct {
	Description *string `json:"description"`
}

type addManagerRequest struct {
	Email string `json:"email"`
}

type managerResponse struct {
	Email   string    `json:"email"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
}

type serviceAccountResponse struct {
	Name        string            `json:"name"`
	Email       string            `json:"email"`
	Description string            `json:"description"`
	CreatedBy   string            `json:"created_by"`
	CreatedAt   time.Time         `json:"created_at"`
	Managers    []managerResponse `json:"managers"`
}

// serviceAccountKeyResponse is a key as managers see it: who minted it, never
// the plaintext.
type serviceAccountKeyResponse struct {
	tokenResponse
	CreatedBy string `json:"created_by,omitempty"`
}

type serviceAccountDetailResponse struct {
	serviceAccountResponse
	Tokens []serviceAccountKeyResponse `json:"tokens"`
}

type createServiceAccountTokenResponse struct {
	serviceAccountKeyResponse
	// Token is the plaintext credential. It is returned only once.
	Token string `json:"token"`
}

func toServiceAccountResponse(a auth.ServiceAccount) serviceAccountResponse {
	managers := make([]managerResponse, 0, len(a.Managers))
	for _, m := range a.Managers {
		managers = append(managers, managerResponse{Email: m.Email, AddedBy: m.AddedBy, AddedAt: m.AddedAt})
	}
	return serviceAccountResponse{
		Name: a.Name, Email: a.Email, Description: a.Description,
		CreatedBy: a.CreatedBy, CreatedAt: a.CreatedAt, Managers: managers,
	}
}

func toServiceAccountKeyResponse(t auth.Token) serviceAccountKeyResponse {
	return serviceAccountKeyResponse{tokenResponse: toTokenResponse(t), CreatedBy: t.CreatedBy}
}

// serviceAccountFailure maps a service error to a JSON response. Unexpected
// errors are logged and reported generically.
func serviceAccountFailure(c echo.Context, action string, err error) error {
	switch {
	case errors.Is(err, auth.ErrSessionRequired):
		return c.JSON(http.StatusForbidden, map[string]string{"error": "managing service accounts requires a verified sign-in"})
	case errors.Is(err, auth.ErrServiceAccountNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "service account not found"})
	case errors.Is(err, auth.ErrManagerNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "manager not found"})
	case errors.Is(err, auth.ErrTokenNotFound):
		return c.JSON(http.StatusNotFound, map[string]string{"error": "token not found"})
	case errors.Is(err, auth.ErrInvalidServiceAccount),
		errors.Is(err, auth.ErrInvalidManager),
		errors.Is(err, auth.ErrInvalidTokenInput):
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, auth.ErrServiceAccountExists):
		return c.JSON(http.StatusConflict, map[string]string{"error": "service account already exists"})
	case errors.Is(err, auth.ErrLastManager):
		return c.JSON(http.StatusConflict, map[string]string{"error": "a service account needs at least one manager; delete the account instead"})
	}
	log.Printf("ERROR %s user_email=%q: %v", action, verifiedPrincipal(c).Email, err)
	return c.JSON(http.StatusInternalServerError, map[string]string{"error": action + " failed"})
}

func (s *server) handleCreateServiceAccount(c echo.Context) error {
	var req createServiceAccountRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request body"})
	}
	caller := verifiedPrincipal(c)
	account, err := s.serviceAccounts.Create(c.Request().Context(), caller, req.Name, req.Description)
	if err != nil {
		return serviceAccountFailure(c, "creating service account", err)
	}
	log.Printf("INFO  service account created name=%s created_by=%q", account.Name, caller.Email)
	return c.JSON(http.StatusCreated, toServiceAccountResponse(account))
}

func (s *server) handleListServiceAccounts(c echo.Context) error {
	accounts, err := s.serviceAccounts.List(c.Request().Context(), verifiedPrincipal(c))
	if err != nil {
		return serviceAccountFailure(c, "listing service accounts", err)
	}
	out := make([]serviceAccountResponse, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, toServiceAccountResponse(a))
	}
	return c.JSON(http.StatusOK, map[string]any{"service_accounts": out})
}

func (s *server) handleGetServiceAccount(c echo.Context) error {
	ctx, caller, name := c.Request().Context(), verifiedPrincipal(c), c.Param("name")
	account, err := s.serviceAccounts.Get(ctx, caller, name)
	if err != nil {
		return serviceAccountFailure(c, "getting service account", err)
	}
	keys, err := s.serviceAccounts.ListTokens(ctx, caller, name)
	if err != nil {
		return serviceAccountFailure(c, "listing service account keys", err)
	}
	out := serviceAccountDetailResponse{serviceAccountResponse: toServiceAccountResponse(account), Tokens: make([]serviceAccountKeyResponse, 0, len(keys))}
	for _, k := range keys {
		out.Tokens = append(out.Tokens, toServiceAccountKeyResponse(k))
	}
	return c.JSON(http.StatusOK, out)
}

func (s *server) handleUpdateServiceAccount(c echo.Context) error {
	var req updateServiceAccountRequest
	if err := c.Bind(&req); err != nil || req.Description == nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "description is required"})
	}
	caller, name := verifiedPrincipal(c), c.Param("name")
	account, err := s.serviceAccounts.UpdateDescription(c.Request().Context(), caller, name, *req.Description)
	if err != nil {
		return serviceAccountFailure(c, "updating service account", err)
	}
	log.Printf("INFO  service account updated name=%s updated_by=%q", account.Name, caller.Email)
	return c.JSON(http.StatusOK, toServiceAccountResponse(account))
}

func (s *server) handleDeleteServiceAccount(c echo.Context) error {
	caller, name := verifiedPrincipal(c), c.Param("name")
	revoked, err := s.serviceAccounts.Delete(c.Request().Context(), caller, name)
	if err != nil {
		return serviceAccountFailure(c, "deleting service account", err)
	}
	log.Printf("INFO  service account deleted name=%s deleted_by=%q keys_revoked=%d", name, caller.Email, revoked)
	return c.NoContent(http.StatusNoContent)
}

func (s *server) handleAddServiceAccountManager(c echo.Context) error {
	var req addManagerRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request body"})
	}
	caller, name := verifiedPrincipal(c), c.Param("name")
	account, err := s.serviceAccounts.AddManager(c.Request().Context(), caller, name, req.Email)
	if err != nil {
		return serviceAccountFailure(c, "adding service account manager", err)
	}
	log.Printf("INFO  service account manager added name=%s manager=%q added_by=%q", name, auth.NormalizeEmail(req.Email), caller.Email)
	return c.JSON(http.StatusOK, toServiceAccountResponse(account))
}

func (s *server) handleRemoveServiceAccountManager(c echo.Context) error {
	caller, name, email := verifiedPrincipal(c), c.Param("name"), c.Param("email")
	account, err := s.serviceAccounts.RemoveManager(c.Request().Context(), caller, name, email)
	if err != nil {
		return serviceAccountFailure(c, "removing service account manager", err)
	}
	log.Printf("INFO  service account manager removed name=%s manager=%q removed_by=%q", name, auth.NormalizeEmail(email), caller.Email)
	return c.JSON(http.StatusOK, toServiceAccountResponse(account))
}

func (s *server) handleCreateServiceAccountToken(c echo.Context) error {
	var req createTokenRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request body"})
	}
	if req.ExpiresInDays < 0 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "expires_in_days must be positive"})
	}
	ttl := time.Duration(req.ExpiresInDays) * 24 * time.Hour
	plaintext, token, err := s.serviceAccounts.CreateToken(c.Request().Context(), verifiedPrincipal(c), c.Param("name"), req.Name, ttl)
	if err != nil {
		return serviceAccountFailure(c, "creating service account key", err)
	}
	log.Printf("INFO  token created user_email=%q kind=%s created_by=%q token_id=%s expires_at=%s",
		token.OwnerEmail, auth.PrincipalKindServiceAccount, token.CreatedBy, token.DisplayID(), token.ExpiresAt.Format(time.RFC3339))
	return c.JSON(http.StatusCreated, createServiceAccountTokenResponse{serviceAccountKeyResponse: toServiceAccountKeyResponse(token), Token: plaintext})
}

func (s *server) handleRevokeServiceAccountToken(c echo.Context) error {
	caller, name, id := verifiedPrincipal(c), c.Param("name"), c.Param("id")
	if err := s.serviceAccounts.RevokeToken(c.Request().Context(), caller, name, id); err != nil {
		return serviceAccountFailure(c, "revoking service account key", err)
	}
	log.Printf("INFO  token revoked service_account=%s revoked_by=%q token_id=%s", name, caller.Email, auth.Token{ID: id}.DisplayID())
	return c.NoContent(http.StatusNoContent)
}
