package apphttp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"orpheus-web/internal/config"
	"orpheus-web/internal/store"
)

const SessionCookieName = "orpheus_session"

type contextKey string

const (
	userIDCtxKey   contextKey = "userID"
	usernameCtxKey contextKey = "username"
)

type SessionClaims struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

type cachedSession struct {
	claims    *SessionClaims
	expiresAt time.Time
}

const maxCachedSessions = 4096

type AuthService struct {
	cfg          config.Config
	store        *store.Store
	secret       []byte
	sessions     sync.Map // token -> cachedSession
	sessionCount atomic.Int32
}

func NewAuthService(cfg config.Config, db *store.Store) *AuthService {
	return &AuthService{
		cfg:    cfg,
		store:  db,
		secret: []byte(cfg.AuthCookieSecret),
	}
}

func (a *AuthService) ValidateCredentials(email, password string) (*store.User, bool) {
	ctx := context.Background()

	user, err := a.store.GetUserByEmail(ctx, email)
	if err == nil {
		hash, hashErr := a.store.GetPasswordForUser(ctx, user.ID)
		if hashErr == nil && hash != "" {
			return user, bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
		}
		// Only an account without a database password may migrate from the
		// legacy env credentials; otherwise they would be a second password.
		if hashErr != nil && !errors.Is(hashErr, pgx.ErrNoRows) {
			return nil, false
		}
	}

	legacy := a.cfg.LegacyAuth
	if legacy.Email != "" && (legacy.Password != "" || legacy.PasswordHash != "") {
		if email != legacy.Email {
			return nil, false
		}
		if legacy.PasswordHash != "" {
			if bcrypt.CompareHashAndPassword([]byte(legacy.PasswordHash), []byte(password)) != nil {
				return nil, false
			}
		} else if password != legacy.Password {
			return nil, false
		}
		user, err = a.provisionFromLegacy(ctx, email, password)
		if err != nil {
			slog.ErrorContext(ctx, "legacy user provisioning failed", "component", "auth", "error", err)
			return nil, false
		}
		return user, true
	}

	return nil, false
}

func (a *AuthService) provisionFromLegacy(ctx context.Context, email, password string) (*store.User, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	user, err := a.store.GetUserByEmail(ctx, email)
	if err == nil {
		if err := a.store.SetPasswordForUser(ctx, user.ID, string(hash)); err != nil {
			return nil, err
		}
		return user, nil
	}

	id := generateID()
	username := strings.Split(email, "@")[0]
	user, err = a.store.CreateUser(ctx, id, username, email, username)
	if err != nil {
		return nil, err
	}
	if err := a.store.SetPasswordForUser(ctx, user.ID, string(hash)); err != nil {
		return nil, err
	}
	return user, nil
}

// RegistrationOpen allows the first account on an empty database, and further
// accounts only when AUTH_REGISTRATION_ENABLED is set: every account can edit
// and delete songs in the shared library.
func (a *AuthService) RegistrationOpen(ctx context.Context) (bool, error) {
	if a.cfg.AuthRegistrationEnabled {
		return true, nil
	}
	exists, err := a.store.UserExists(ctx)
	return !exists, err
}

func (a *AuthService) RegisterUser(username, email, password string) (*store.User, error) {
	ctx := context.Background()
	id := generateID()
	user, err := a.store.CreateUser(ctx, id, username, email, username)
	if err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	if err := a.store.SetPasswordForUser(ctx, user.ID, string(hash)); err != nil {
		return nil, err
	}
	return user, nil
}

func UserIDFromContext(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(userIDCtxKey).(string)
	return userID, ok && userID != ""
}

func generateID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (a *AuthService) CreateSessionToken(userID, username string) (string, error) {
	now := time.Now().UTC()
	claims := SessionClaims{
		UserID:   userID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(7 * 24 * time.Hour)),
			Issuer:    "orpheus",
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(a.cfg.AuthCookieSecret))
}

func (a *AuthService) SetSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   7 * 24 * 60 * 60,
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *AuthService) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *AuthService) SessionFromRequest(r *http.Request) (*SessionClaims, error) {
	var tokenString string

	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		tokenString = cookie.Value
	}
	if tokenString == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			tokenString = strings.TrimPrefix(auth, "Bearer ")
		}
	}
	if tokenString == "" {
		return nil, errors.New("no session token")
	}

	if cached, ok := a.sessions.Load(tokenString); ok {
		entry := cached.(cachedSession)
		if time.Now().Before(entry.expiresAt) {
			return entry.claims, nil
		}
		if _, deleted := a.sessions.LoadAndDelete(tokenString); deleted {
			a.sessionCount.Add(-1)
		}
	}

	secret := a.secret
	if len(secret) == 0 && a.cfg.AuthCookieSecret != "" {
		secret = []byte(a.cfg.AuthCookieSecret)
	}
	token, err := jwt.ParseWithClaims(tokenString, &SessionClaims{}, func(t *jwt.Token) (any, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*SessionClaims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid session token")
	}
	if claims.ExpiresAt != nil && time.Now().Before(claims.ExpiresAt.Time) {
		if a.sessionCount.Load() >= maxCachedSessions {
			now := time.Now()
			a.sessions.Range(func(k, v any) bool {
				if !now.Before(v.(cachedSession).expiresAt) {
					if _, deleted := a.sessions.LoadAndDelete(k); deleted {
						a.sessionCount.Add(-1)
					}
				}
				return true
			})
		}
		if a.sessionCount.Load() < maxCachedSessions {
			if _, loaded := a.sessions.LoadOrStore(tokenString, cachedSession{
				claims:    claims,
				expiresAt: claims.ExpiresAt.Time,
			}); !loaded {
				a.sessionCount.Add(1)
			}
		}
	}
	return claims, nil
}

func (a *AuthService) UserAndUsernameFromRequest(r *http.Request) (string, string, error) {
	claims, err := a.SessionFromRequest(r)
	if err != nil {
		return "", "", err
	}
	return claims.UserID, claims.Username, nil
}

func (a *AuthService) HasPasskey(userID string) bool {
	ctx := context.Background()
	pks, err := a.store.GetPasskeysByUserID(ctx, userID)
	if err != nil {
		return false
	}
	return len(pks) > 0
}
