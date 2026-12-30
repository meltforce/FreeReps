package whoop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/claude/freereps/internal/storage"
)

const (
	defaultAuthorizeURL = "https://api.prod.whoop.com/oauth/oauth2/auth"
	defaultTokenURL     = "https://api.prod.whoop.com/oauth/oauth2/token"

	// Without offline WHOOP issues no refresh token.
	whoopScopes = "offline read:sleep"

	// refreshBuffer is how far before expiry the token is refreshed. Access
	// tokens live an hour.
	refreshBuffer = 5 * time.Minute
)

// tokenStore is the part of storage the token handling uses.
type tokenStore interface {
	GetWhoopToken(ctx context.Context, userID int) (*storage.WhoopToken, error)
	UpdateWhoopToken(ctx context.Context, tok storage.WhoopToken) error
	ConnectWhoop(ctx context.Context, tok storage.WhoopToken) error
	DeleteWhoopToken(ctx context.Context, userID int) error
}

// TokenManager handles the OAuth2 flow with each user's own app credentials.
type TokenManager struct {
	store        tokenStore
	client       *Client
	httpClient   *http.Client
	authorizeURL string
	tokenURL     string

	// locks holds one *sync.Mutex per user. WHOOP rotates the refresh token,
	// and of two concurrent refreshes the second fails; a manual sync can run
	// next to the scheduled one.
	locks sync.Map
}

// NewTokenManager creates a token manager.
func NewTokenManager(db *storage.DB, client *Client) *TokenManager {
	return &TokenManager{
		store:        db,
		client:       client,
		httpClient:   &http.Client{Timeout: 15 * time.Second},
		authorizeURL: defaultAuthorizeURL,
		tokenURL:     defaultTokenURL,
	}
}

func (tm *TokenManager) lock(userID int) func() {
	v, _ := tm.locks.LoadOrStore(userID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (tm *TokenManager) credentials(ctx context.Context, userID int) (*storage.WhoopToken, error) {
	stored, err := tm.store.GetWhoopToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	if stored == nil || stored.ClientID == "" {
		return nil, fmt.Errorf("no whoop credentials configured for user %d", userID)
	}
	return stored, nil
}

// AuthorizeURL returns the consent page. state has to be eight characters long.
func (tm *TokenManager) AuthorizeURL(ctx context.Context, userID int, redirectURI, state string) (string, error) {
	stored, err := tm.credentials(ctx, userID)
	if err != nil {
		return "", err
	}
	params := url.Values{
		"response_type": {"code"},
		"client_id":     {stored.ClientID},
		"redirect_uri":  {redirectURI},
		"scope":         {whoopScopes},
		"state":         {state},
	}
	return tm.authorizeURL + "?" + params.Encode(), nil
}

// ExchangeCode exchanges an authorization code for tokens and stores them.
func (tm *TokenManager) ExchangeCode(ctx context.Context, code, redirectURI string, userID int) error {
	defer tm.lock(userID)()
	stored, err := tm.credentials(ctx, userID)
	if err != nil {
		return err
	}
	_, err = tm.requestToken(ctx, stored, url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {redirectURI},
	}, tm.store.ConnectWhoop)
	return err
}

// GetValidToken returns an access token, refreshed when it is close to expiry.
// The new pair is stored before it is handed out: the old refresh token is
// already dead at that point.
func (tm *TokenManager) GetValidToken(ctx context.Context, userID int) (string, error) {
	defer tm.lock(userID)()
	return tm.validToken(ctx, userID)
}

func (tm *TokenManager) validToken(ctx context.Context, userID int) (string, error) {
	stored, err := tm.credentials(ctx, userID)
	if err != nil {
		return "", err
	}
	if stored.AccessToken == "" {
		return "", fmt.Errorf("whoop is not authorized for user %d", userID)
	}
	if time.Until(stored.ExpiresAt) > refreshBuffer {
		return stored.AccessToken, nil
	}
	return tm.requestToken(ctx, stored, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {stored.RefreshToken},
		"scope":         {"offline"},
	}, tm.store.UpdateWhoopToken)
}

// Disconnect revokes the access at WHOOP and removes everything stored for the
// connection. The nights stay. A failed revocation is returned after the local
// data is gone, so that a dead token cannot block disconnecting.
func (tm *TokenManager) Disconnect(ctx context.Context, userID int) (revokeErr, err error) {
	defer tm.lock(userID)()
	stored, err := tm.store.GetWhoopToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	if stored != nil && stored.AccessToken != "" {
		token, tokenErr := tm.validToken(ctx, userID)
		if tokenErr != nil {
			revokeErr = tokenErr
		} else {
			revokeErr = tm.client.RevokeAccess(ctx, token)
		}
	}
	return revokeErr, tm.store.DeleteWhoopToken(ctx, userID)
}

// oauthErrors are the codes of RFC 6749, section 5.2. Any other value in the
// error field could be text about the user and is not repeated.
var oauthErrors = []string{
	"invalid_request", "invalid_client", "invalid_grant",
	"unauthorized_client", "unsupported_grant_type", "invalid_scope",
}

// requestToken posts to the token endpoint and hands the pair it returns to
// save.
func (tm *TokenManager) requestToken(ctx context.Context, stored *storage.WhoopToken, form url.Values,
	save func(context.Context, storage.WhoopToken) error) (string, error) {
	op := form.Get("grant_type")
	form.Set("client_id", stored.ClientID)
	form.Set("client_secret", stored.ClientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tm.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("creating whoop token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := tm.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("executing whoop token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("reading whoop token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e) // the code is a bonus; the status is enough
		if !slices.Contains(oauthErrors, e.Error) {
			e.Error = ""
		}
		return "", &APIError{Op: op, Status: resp.StatusCode, Code: e.Error}
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", fmt.Errorf("decoding whoop token response: %w", err)
	}
	if tok.AccessToken == "" || tok.RefreshToken == "" {
		return "", fmt.Errorf("whoop %s returned no token pair", op)
	}
	if err := save(ctx, storage.WhoopToken{
		UserID:       stored.UserID,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}
