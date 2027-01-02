package authsvc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/db"
)

// CookieName is the session cookie.
const CookieName = "vesper_session"

// CSRFHeader carries the double-submit token on mutations.
const CSRFHeader = "X-Vesper-CSRF"

// Principal is the authenticated caller attached to request context.
type Principal struct {
	SessionID   string
	UserID      string
	Name        string
	DisplayName string
	IP          string
	CSRFToken   string
	Perms       map[string]bool
}

// Can reports whether the principal holds a permission code.
func (p *Principal) Can(code string) bool {
	if p == nil {
		return false
	}
	return p.Perms[code]
}

// Service is the auth surface.
type Service struct {
	db     *gorm.DB
	ttl    time.Duration
	secure bool // Set-Cookie Secure flag (TLS-terminated central)

	throttleMu   sync.Mutex
	throttleFail map[string]*failCount // ip|name -> counter
}

type failCount struct {
	n    int
	last time.Time
}

// New builds the service. ttl <= 0 defaults to 24h.
func New(d *gorm.DB, ttl time.Duration, secure bool) *Service {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Service{db: d, ttl: ttl, secure: secure, throttleFail: map[string]*failCount{}}
}

// --- seed ------------------------------------------------------------------------

// SeedBuiltin installs the builtin roles/permissions and the bootstrap admin
// when no user exists. Bootstrap admin: name from adminName, password from
// adminPassword (env); logged as a warning when the default password is used.
func (s *Service) SeedBuiltin(adminName, adminPassword string) error {
	// Permissions.
	for _, code := range AllPermissions() {
		var cnt int64
		s.db.Model(&db.Permission{}).Where("code = ?", code).Count(&cnt)
		if cnt == 0 {
			module := strings.SplitN(code, ":", 2)[0]
			s.db.Create(&db.Permission{
				ID: newUUID(), Code: code, Module: module,
				Description: code,
			})
		}
	}
	// Roles + role-permission links.
	for _, r := range BuiltinRoles {
		var role db.Role
		err := s.db.Where("name = ?", r.Name).First(&role).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			role = db.Role{ID: newUUID(), Name: r.Name, Builtin: true, Description: r.Description}
			s.db.Create(&role)
		} else if err != nil {
			return err
		}
		for _, code := range r.Perms {
			var perm db.Permission
			if err := s.db.Where("code = ?", code).First(&perm).Error; err != nil {
				slog.Warn("seed perm missing", "code", code)
				continue
			}
			var cnt int64
			s.db.Model(&db.RolePermission{}).
				Where("role_id = ? AND permission_id = ?", role.ID, perm.ID).Count(&cnt)
			if cnt == 0 {
				s.db.Create(&db.RolePermission{RoleID: role.ID, PermissionID: perm.ID})
			}
		}
	}
	// Bootstrap admin.
	var users int64
	s.db.Model(&db.User{}).Count(&users)
	if users > 0 {
		return nil
	}
	if adminName == "" {
		adminName = "admin"
	}
	if adminPassword == "" {
		adminPassword = "admin"
		slog.Warn("bootstrap admin using DEFAULT password — change it",
			"name", adminName)
	}
	hash, err := HashPassword(adminPassword)
	if err != nil {
		return err
	}
	user := db.User{
		ID: newUUID(), Name: adminName, DisplayName: adminName,
		PasswordHash: hash, Status: "active",
	}
	if err := s.db.Create(&user).Error; err != nil {
		return err
	}
	var owner db.Role
	if err := s.db.Where("name = ?", "owner").First(&owner).Error; err != nil {
		return err
	}
	return s.db.Create(&db.UserRole{UserID: user.ID, RoleID: owner.ID}).Error
}

// --- login / sessions ---------------------------------------------------------------

var (
	// ErrBadCredentials is returned by Login on a wrong name/password.
	ErrBadCredentials = errors.New("invalid name or password")
	// ErrThrottled is returned when the login throttle trips.
	ErrThrottled = errors.New("login attempts exceeded; retry later")
)

// LoginResult carries the session cookie value + the profile payload.
type LoginResult struct {
	CookieValue string
	SessionID   string
	CSRFToken   string
	User        db.User
	Perms       []string
}

// Login verifies credentials and opens a session.
func (s *Service) Login(ctx context.Context, name, password, otp, ip, userAgent string) (*LoginResult, error) {
	// Throttle: 10 failures per ip|name per 5 minutes.
	s.throttleMu.Lock()
	key := ip + "|" + name
	fc := s.throttleFail[key]
	if fc == nil || time.Since(fc.last) > 5*time.Minute {
		fc = &failCount{last: time.Now()}
		s.throttleFail[key] = fc
	}
	fc.last = time.Now()
	if fc.n >= 10 {
		s.throttleMu.Unlock()
		return nil, ErrThrottled
	}
	s.throttleMu.Unlock()

	var user db.User
	err := s.db.WithContext(ctx).Where("name = ?", name).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || !VerifyPassword(user.PasswordHash, password) {
		s.throttleMu.Lock()
		fc.n++
		s.throttleMu.Unlock()
		return nil, ErrBadCredentials
	}
	if user.Status != "active" {
		return nil, fmt.Errorf("account %s", user.Status)
	}
	// M2.14: the second factor. A user with a TOTP secret and no otp in
	// hand gets ErrOTPREquired (the handler answers 200 {otp_required},
	// no session). With otp: verified here, wrong code counts as a
	// credential failure through the same throttle.
	if user.TOTPSecretEnc != nil && *user.TOTPSecretEnc != "" {
		if otp == "" {
			return nil, ErrOTPREquired
		}
		ok, terr := VerifyTOTP(*user.TOTPSecretEnc, otp)
		if terr != nil || !ok {
			s.throttleMu.Lock()
			fc.n++
			s.throttleMu.Unlock()
			return nil, ErrBadCredentials
		}
	}
	s.throttleMu.Lock()
	delete(s.throttleFail, key)
	s.throttleMu.Unlock()

	// Session: 32B random cookie value; row id = SHA-256 hex.
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	cookieValue := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(cookieValue))
	sessionID := hex.EncodeToString(sum[:])
	csrfRaw := make([]byte, 16)
	rand.Read(csrfRaw)
	csrfToken := hex.EncodeToString(csrfRaw)

	now := time.Now()
	sess := db.Session{
		ID: sessionID, UserID: user.ID, CSRFToken: csrfToken,
		IP: ip, UserAgent: truncate(userAgent, 256),
		LastSeenAt: now, ExpiresAt: now.Add(s.ttl),
	}
	if err := s.db.WithContext(ctx).Create(&sess).Error; err != nil {
		return nil, err
	}
	now2 := now
	user.LastLoginAt = &now2
	user.LastLoginIP = ip
	s.db.Model(&user).Updates(map[string]any{"last_login_at": now, "last_login_ip": ip})

	perms, err := s.PermissionsFor(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	return &LoginResult{
		CookieValue: cookieValue, SessionID: sessionID, CSRFToken: csrfToken,
		User: user, Perms: perms,
	}, nil
}

// Logout deletes the session row.
func (s *Service) Logout(ctx context.Context, sessionID string) {
	s.db.WithContext(ctx).Where("id = ?", sessionID).Delete(&db.Session{})
}

// Touch refreshes LastSeenAt (best effort).
func (s *Service) Touch(ctx context.Context, sessionID string) {
	s.db.WithContext(ctx).Model(&db.Session{}).
		Where("id = ?", sessionID).Update("last_seen_at", time.Now())
}

// Session loads a live session by cookie value (sha256 lookup).
func (s *Service) Session(ctx context.Context, cookieValue string) (*db.Session, error) {
	sum := sha256.Sum256([]byte(cookieValue))
	var sess db.Session
	err := s.db.WithContext(ctx).Where("id = ? AND expires_at > ?",
		hex.EncodeToString(sum[:]), time.Now()).First(&sess).Error
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// PermissionsFor resolves the role union for a user.
func (s *Service) PermissionsFor(ctx context.Context, userID string) ([]string, error) {
	var rows []struct {
		Code string
	}
	err := s.db.WithContext(ctx).Table("role_permissions").
		Select("permissions.code AS code").
		Joins("JOIN user_roles ON user_roles.role_id = role_permissions.role_id").
		Joins("JOIN permissions ON permissions.id = role_permissions.permission_id").
		Where("user_roles.user_id = ?", userID).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if !seen[r.Code] {
			seen[r.Code] = true
			out = append(out, r.Code)
		}
	}
	return out, nil
}

// PrincipalOf builds the request principal from a session + user.
func (s *Service) PrincipalOf(ctx context.Context, sess *db.Session, user *db.User) (*Principal, error) {
	perms, err := s.PermissionsFor(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(perms))
	for _, p := range perms {
		set[p] = true
	}
	return &Principal{
		SessionID: sess.ID, UserID: user.ID, Name: user.Name,
		DisplayName: user.DisplayName, IP: sess.IP, CSRFToken: sess.CSRFToken,
		Perms: set,
	}, nil
}

// --- middleware helpers --------------------------------------------------------------

// CookieValue extracts the session cookie from a request.
func CookieValue(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// SetSessionCookie writes the session cookie.
func SetSessionCookie(w http.ResponseWriter, value string, ttl time.Duration, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(ttl),
	})
}

// --- throttle reset (tests) -------------------------------------------------------------

// ResetThrottle clears the login throttle table.
func (s *Service) ResetThrottle() {
	s.throttleMu.Lock()
	s.throttleFail = map[string]*failCount{}
	s.throttleMu.Unlock()
}

func newUUID() string {
	u, err := uuid.NewV7()
	if err != nil {
		return fmt.Sprintf("uuid-%d", time.Now().UnixNano())
	}
	return u.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---- TOTP enrollment (M2.14, mpn 的 totp 吸纳) -----------------------------------

// EnrollTOTP mints a fresh secret + provisioning URL. It does NOT save —
// the client shows the secret (manual entry; no QR lib), the user adds it
// to their authenticator, then EnableTOTP confirms with a live code.
func (s *Service) EnrollTOTP(ctx context.Context, userID string) (secret, url string, err error) {
	secret, err = NewTOTPSecret()
	if err != nil {
		return "", "", err
	}
	var user db.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return "", "", err
	}
	return secret, TOTPProvisionURL(user.Name, secret), nil
}

// EnableTOTP verifies a code against the (client-returned) secret and
// saves it. The secret round-trips through the client — same trust model
// as scanning a QR that the server also shows as text.
func (s *Service) EnableTOTP(ctx context.Context, userID, secret, code string) error {
	ok, err := VerifyTOTP(secret, code)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("验证码不对——检查手机时间或换相邻窗口的码")
	}
	res := s.db.WithContext(ctx).Model(&db.User{}).Where("id = ?", userID).
		Update("totp_secret_enc", secret)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("用户不存在")
	}
	return nil
}

// DisableTOTP clears the secret behind a password re-entry.
func (s *Service) DisableTOTP(ctx context.Context, userID, password string) error {
	var user db.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return err
	}
	if !VerifyPassword(user.PasswordHash, password) {
		return ErrBadCredentials
	}
	return s.db.WithContext(ctx).Model(&db.User{}).Where("id = ?", userID).
		Update("totp_secret_enc", nil).Error
}
