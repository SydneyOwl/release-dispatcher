package httpapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
	qrcode "github.com/skip2/go-qrcode"
)

const sessionCookie = "__Host-release_dispatcher"
const sessionLifetime = 12 * time.Hour

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
var otpPattern = regexp.MustCompile(`^[0-9]{6}$`)

const authWindow = 3 * time.Minute
const maxAuthAttempts = 12

type authAttempts struct {
	since time.Time
	count int
}

type authLimiter struct {
	mu       sync.Mutex
	entries  map[netip.Addr]authAttempts
	overflow authAttempts
}

func (l *authLimiter) allowed(ip netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	attempt, known := l.entries[ip]
	if !known && len(l.entries) >= 2048 {
		attempt = l.overflow
	}
	return now.Sub(attempt.since) >= authWindow || attempt.count < maxAuthAttempts
}

func (l *authLimiter) failed(ip netip.Addr) {
	l.recordAttempt(ip)
}

func (l *authLimiter) recordAttempt(ip netip.Addr) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.entries == nil {
		l.entries = make(map[netip.Addr]authAttempts)
	}
	attempt, known := l.entries[ip]
	if !known && len(l.entries) >= 2048 {
		for address, entry := range l.entries {
			if now.Sub(entry.since) >= authWindow {
				delete(l.entries, address)
			}
		}
		if len(l.entries) >= 2048 {
			l.overflow = incrementAttempts(l.overflow, now)
			return l.overflow.count
		}
	}
	attempt = incrementAttempts(attempt, now)
	l.entries[ip] = attempt
	return attempt.count
}

func incrementAttempts(attempt authAttempts, now time.Time) authAttempts {
	if now.Sub(attempt.since) >= authWindow {
		attempt = authAttempts{since: now}
	}
	attempt.count++
	return attempt
}

func (a *app) requestIP(r *http.Request) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(host)
	peer = peer.Unmap()
	if a.trustedProxy.Contains(peer) {
		frontend := r.Header.Values("X-Real-IP")
		if len(frontend) == 1 {
			if addr, err := netip.ParseAddr(frontend[0]); err == nil {
				peer = addr.Unmap()
			}
		}
	}
	if peer.Is6() {
		peer = netip.PrefixFrom(peer, 64).Masked().Addr()
	}
	return peer
}

func randomBytes(size int) []byte {
	out := make([]byte, size)
	rand.Read(out)
	return out
}

func newToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(32))
}

func digestToken(value string) []byte {
	sum := sha256.Sum256([]byte(value))
	return sum[:]
}

func derivePassword(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600_000, 32)
}

type account struct {
	Name               string `json:"username"`
	TOTP               bool   `json:"totp"`
	salt, hash, sealed []byte
	counter            int64
}

func (a *app) account(ctx context.Context) (account, error) {
	v, err := a.db.Admin(ctx)
	return account{Name: v.Username, TOTP: len(v.TOTP) != 0, salt: v.PasswordSalt, hash: v.PasswordHash, sealed: v.TOTP, counter: v.LastCounter}, err
}

func (v account) passwordMatches(password string) bool {
	if len(password) == 0 || len(password) > 256 {
		return false
	}
	hash, err := derivePassword(password, v.salt)
	return err == nil && subtle.ConstantTimeCompare(hash, v.hash) == 1
}

func (a *app) crypt() (cipher.AEAD, error) {
	block, err := aes.NewCipher(a.master)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (a *app) seal(plain []byte, purpose string) ([]byte, error) {
	box, err := a.crypt()
	if err != nil {
		return nil, err
	}
	return box.Seal(nil, nil, plain, []byte(purpose)), nil
}

func (a *app) unseal(sealed []byte, purpose string) ([]byte, error) {
	box, err := a.crypt()
	if err != nil {
		return nil, err
	}
	return box.Open(nil, nil, sealed, []byte(purpose))
}

func totpCounter(secret []byte, code string, previous int64, now time.Time) (int64, bool) {
	if !otpPattern.MatchString(code) {
		return 0, false
	}
	step := now.Unix() / 30
	for counter := step; counter <= step+1; counter++ {
		if counter > previous && matchesOTP(secret, code, counter) {
			return counter, true
		}
	}
	if step-1 > previous && matchesOTP(secret, code, step-1) {
		return step - 1, true
	}
	return 0, false
}

func matchesOTP(secret []byte, code string, counter int64) bool {
	return subtle.ConstantTimeCompare([]byte(code), []byte(otpCode(secret, counter))) == 1
}

func otpCode(secret []byte, counter int64) string {
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(counter))
	mac := hmac.New(sha1.New, secret)
	mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	value := (binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff) % 1000000
	return fmt.Sprintf("%06d", value)
}

func (a *app) requireSession(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	cookie, err := r.Cookie(a.sessionCookieName())
	if err != nil || !tokenPattern.MatchString(cookie.Value) {
		problem(w, 401, "login_required", "请先登录。")
		return nil, false
	}
	digest := digestToken(cookie.Value)
	valid, err := a.db.ValidSession(r.Context(), digest, time.Now().Unix())
	if err != nil {
		internal(w, err)
		return nil, false
	}
	if !valid {
		problem(w, 401, "login_required", "登录已过期，请重新登录。")
		return nil, false
	}
	return digest, true
}

func (a *app) sessionCookieName() string {
	if a.localHTTP() {
		return "release_dispatcher_local"
	}
	return sessionCookie
}

func (a *app) setSession(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.sessionCookieName(), Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: !a.localHTTP(), SameSite: http.SameSiteStrictMode,
	})
}

func createSession(ctx context.Context, tx *store.Store, now time.Time) (string, error) {
	token := newToken()
	err := tx.CreateSession(ctx, store.Session{Digest: digestToken(token), Expires: now.Add(sessionLifetime).Unix()}, now.Unix())
	return token, err
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	var input struct{ Username, Password, Code string }
	if !decodeJSON(w, r, &input) {
		return
	}
	ip := a.requestIP(r)
	if !a.limit.allowed(ip) {
		w.Header().Set("Retry-After", "180")
		problem(w, 429, "rate_limited", "尝试次数过多，请稍后再试。")
		return
	}
	select {
	case a.authSlots <- struct{}{}:
		defer func() { <-a.authSlots }()
	default:
		problem(w, 429, "rate_limited", "登录请求过多，请稍后再试。")
		return
	}
	v, err := a.account(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		problem(w, 428, "setup_required", "请先创建管理员。")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	passwordOK := v.passwordMatches(input.Password)
	if !passwordOK || input.Username != v.Name {
		a.limit.failed(ip)
		problem(w, 401, "invalid_login", "账号或密码错误。")
		return
	}
	if v.TOTP && input.Code == "" {
		problem(w, 428, "totp_required", "请输入验证器生成的六位验证码。")
		return
	}
	ctx := r.Context()
	now := time.Now()
	var counter int64
	if v.TOTP {
		secret, err := a.unseal(v.sealed, "admin-totp")
		if err != nil {
			internal(w, err)
			return
		}
		var ok bool
		counter, ok = totpCounter(secret, input.Code, v.counter, now)
		if !ok {
			a.limit.failed(ip)
			problem(w, 401, "invalid_code", "验证码无效或已使用。")
			return
		}
	}
	token, err := a.finishLogin(ctx, v, counter, now)
	if err != nil {
		report(w, err)
		return
	}
	a.setSession(w, token, int(sessionLifetime.Seconds()))
	jsonResponse(w, 200, v)
}

func (a *app) finishLogin(ctx context.Context, verified account, counter int64, now time.Time) (string, error) {
	var token string
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		// Password verification runs outside the transaction, so a password change may have committed since.
		changedError := issue(409, "login_changed", "安全设置已变更，请重新登录。")
		current, err := tx.Admin(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return changedError
		}
		if err != nil {
			return err
		}
		if current.Username != verified.Name || !bytes.Equal(current.PasswordSalt, verified.salt) ||
			subtle.ConstantTimeCompare(current.PasswordHash, verified.hash) != 1 {
			return changedError
		}
		if verified.TOTP {
			changed, err := tx.AdvanceTOTP(ctx, verified.sealed, counter)
			if err != nil {
				return err
			}
			if !changed {
				return changedError
			}
		} else if len(current.TOTP) != 0 {
			return issue(428, "totp_required", "请输入验证器生成的六位验证码。")
		}
		token, err = createSession(ctx, tx, now)
		return err
	})
	return token, err
}

func (a *app) totpSetup(w http.ResponseWriter, r *http.Request, session []byte) {
	v, err := a.account(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	if v.TOTP {
		problem(w, 409, "totp_enabled", "两步验证已启用。")
		return
	}
	secret := randomBytes(20)
	sealed, err := a.seal(secret, "pending-totp-"+base64.RawURLEncoding.EncodeToString(session))
	if err == nil {
		until := time.Now().Add(10 * time.Minute).Unix()
		err = a.db.SetPendingTOTP(r.Context(), session, sealed, &until)
	}
	if err != nil {
		internal(w, err)
		return
	}
	key := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	otp := url.URL{Scheme: "otpauth", Host: "totp", Path: "/Release Dispatcher:" + v.Name, RawQuery: url.Values{"secret": {key}, "issuer": {"Release Dispatcher"}}.Encode()}
	png, err := qrcode.Encode(otp.String(), qrcode.Medium, 192)
	if err != nil {
		internal(w, err)
		return
	}
	jsonResponse(w, 200, map[string]string{"secret": key, "image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}

func (a *app) totpChange(w http.ResponseWriter, r *http.Request, session []byte, enable bool) {
	var input struct{ Password, Code string }
	if !decodeJSON(w, r, &input) {
		return
	}
	ip := a.requestIP(r)
	if !a.totpLimit.allowed(ip) {
		w.Header().Set("Retry-After", "180")
		problem(w, 429, "rate_limited", "尝试次数过多，请稍后再试。")
		return
	}
	select {
	case a.authSlots <- struct{}{}:
		defer func() { <-a.authSlots }()
	default:
		problem(w, 429, "rate_limited", "请求过多，请稍后再试。")
		return
	}
	v, err := a.account(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	if v.TOTP == enable {
		problem(w, 409, "totp_changed", "两步验证状态已变更。")
		return
	}
	if !v.passwordMatches(input.Password) {
		a.totpLimit.failed(ip)
		problem(w, 400, "invalid_password", "当前密码不正确。")
		return
	}
	purpose := "admin-totp"
	sealed := v.sealed
	if enable {
		sealed, err = a.db.PendingTOTP(r.Context(), session, time.Now().Unix())
		if errors.Is(err, store.ErrNotFound) {
			problem(w, 409, "totp_setup_expired", "设置已过期，请重新生成密钥。")
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		purpose = "pending-totp-" + base64.RawURLEncoding.EncodeToString(session)
	}
	secret, err := a.unseal(sealed, purpose)
	if err != nil {
		internal(w, err)
		return
	}
	counter, ok := totpCounter(secret, input.Code, v.counter, time.Now())
	if !ok {
		a.totpLimit.failed(ip)
		problem(w, 400, "invalid_code", "验证码无效或已使用。")
		return
	}
	var next []byte
	if enable {
		next, err = a.seal(secret, "admin-totp")
		if err != nil {
			internal(w, err)
			return
		}
	}
	ctx := r.Context()
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		changedError := issue(409, "totp_changed", "两步验证状态已变更，请重新打开设置。")
		now := time.Now().Unix()
		valid, err := tx.ValidSession(ctx, session, now)
		if err != nil {
			return err
		}
		if !valid {
			return issue(401, "login_required", "登录已过期，请重新登录。")
		}
		if enable {
			pending, err := tx.PendingTOTP(ctx, session, now)
			if errors.Is(err, store.ErrNotFound) || (err == nil && !bytes.Equal(pending, sealed)) {
				return changedError
			}
			if err != nil {
				return err
			}
		}
		changed, err := tx.ChangeTOTP(ctx, v.sealed, next, counter)
		if err != nil {
			return err
		}
		if !changed {
			return changedError
		}
		if err := tx.DeleteOtherSessions(ctx, session); err != nil {
			return err
		}
		return tx.SetPendingTOTP(ctx, session, nil, nil)
	})
	if err != nil {
		report(w, err)
		return
	}
	v.TOTP = enable
	jsonResponse(w, 200, v)
}

func (a *app) changePassword(w http.ResponseWriter, r *http.Request, session []byte) {
	var input struct{ CurrentPassword, NewPassword, Code string }
	if !decodeJSON(w, r, &input) {
		return
	}
	if len(input.NewPassword) < 14 || len(input.NewPassword) > 256 {
		problem(w, 400, "invalid_new_password", "新密码须为 14–256 字节。")
		return
	}
	ip := a.requestIP(r)
	if !a.totpLimit.allowed(ip) {
		w.Header().Set("Retry-After", "180")
		problem(w, 429, "rate_limited", "尝试次数过多，请稍后再试。")
		return
	}
	select {
	case a.authSlots <- struct{}{}:
		defer func() { <-a.authSlots }()
	default:
		problem(w, 429, "rate_limited", "请求过多，请稍后再试。")
		return
	}
	ctx := r.Context()
	v, err := a.account(ctx)
	if err != nil {
		internal(w, err)
		return
	}
	if !v.passwordMatches(input.CurrentPassword) {
		a.totpLimit.failed(ip)
		problem(w, 400, "invalid_password", "当前密码不正确。")
		return
	}
	var counter int64
	if v.TOTP {
		secret, err := a.unseal(v.sealed, "admin-totp")
		if err != nil {
			internal(w, err)
			return
		}
		var ok bool
		counter, ok = totpCounter(secret, input.Code, v.counter, time.Now())
		if !ok {
			a.totpLimit.failed(ip)
			problem(w, 400, "invalid_code", "验证码无效或已使用。")
			return
		}
	}
	salt := randomBytes(16)
	hash, err := derivePassword(input.NewPassword, salt)
	if err != nil {
		internal(w, err)
		return
	}
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		changedError := issue(409, "account_changed", "账号安全设置已变更，请重新打开设置。")
		valid, err := tx.ValidSession(ctx, session, time.Now().Unix())
		if err != nil {
			return err
		}
		if !valid {
			return issue(401, "login_required", "登录已过期，请重新登录。")
		}
		if v.TOTP {
			advanced, err := tx.AdvanceTOTP(ctx, v.sealed, counter)
			if err != nil {
				return err
			}
			if !advanced {
				return changedError
			}
		} else {
			current, err := tx.Admin(ctx)
			if err != nil {
				return err
			}
			if len(current.TOTP) != 0 {
				return changedError
			}
		}
		changed, err := tx.ChangePassword(ctx, v.hash, salt, hash)
		if err != nil {
			return err
		}
		if !changed {
			return changedError
		}
		return tx.DeleteOtherSessions(ctx, session)
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func bearer(r *http.Request) string {
	if len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	prefix, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(prefix, "Bearer") || !tokenPattern.MatchString(value) {
		return ""
	}
	return value
}
