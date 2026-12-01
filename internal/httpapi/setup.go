package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const setupCodeLifetime = 10 * time.Minute

// PrepareSetupCode rotates the one-time code on startup until an administrator exists.
func PrepareSetupCode(ctx context.Context, db *store.Store, now time.Time) (string, error) {
	var code string
	err := db.Transaction(ctx, func(tx *store.Store) error {
		initialized, err := tx.HasAdmin(ctx)
		if err != nil || initialized {
			return err
		}
		code = newToken()
		return tx.PutSetupCode(ctx, store.SetupCode{ID: 1, Digest: digestToken(code), Expires: now.Add(setupCodeLifetime).Unix()})
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// ResetAdministrator removes the administrator, its two-step verification and
// every session, then issues a setup code for creating the administrator again.
func ResetAdministrator(ctx context.Context, db *store.Store, now time.Time) (string, error) {
	code := newToken()
	err := db.Transaction(ctx, func(tx *store.Store) error {
		if err := tx.DeleteAdmin(ctx); err != nil {
			return err
		}
		if err := tx.DeleteAllSessions(ctx); err != nil {
			return err
		}
		return tx.PutSetupCode(ctx, store.SetupCode{ID: 1, Digest: digestToken(code), Expires: now.Add(setupCodeLifetime).Unix()})
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

func (a *app) setupStatus(w http.ResponseWriter, r *http.Request) {
	initialized, err := a.db.HasAdmin(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	jsonResponse(w, 200, map[string]bool{"required": !initialized})
}

func (a *app) setup(w http.ResponseWriter, r *http.Request) {
	var input struct{ Username, Password, Code string }
	if !decodeJSON(w, r, &input) {
		return
	}
	ctx := r.Context()
	ip := a.requestIP(r)
	if !a.limit.allowed(ip) {
		w.Header().Set("Retry-After", "180")
		problem(w, 429, "rate_limited", "尝试次数过多，请稍后再试。")
		return
	}
	name := strings.TrimSpace(input.Username)
	if !usernamePattern.MatchString(name) || len(input.Password) < 14 || len(input.Password) > 256 {
		problem(w, 400, "invalid_setup_account", "用户名须为 1–64 位英文字母、数字、点、下划线或连字符，密码须为 14–256 字节。")
		return
	}
	digest := digestToken(strings.TrimSpace(input.Code))
	if err := checkSetupCode(ctx, a.db, digest, time.Now()); err != nil {
		var status *apiError
		if errors.As(err, &status) && status.status == 401 {
			a.limit.failed(ip)
		}
		report(w, err)
		return
	}
	select {
	case a.authSlots <- struct{}{}:
		defer func() { <-a.authSlots }()
	default:
		problem(w, 429, "rate_limited", "请求过多，请稍后再试。")
		return
	}

	salt := randomBytes(16)
	hash, err := derivePassword(input.Password, salt)
	if err != nil {
		internal(w, err)
		return
	}
	var token string
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		now := time.Now()
		if err := checkSetupCode(ctx, tx, digest, now); err != nil {
			return err
		}
		if err := tx.CreateAdmin(ctx, store.Admin{ID: 1, Username: name, PasswordSalt: salt, PasswordHash: hash, LastCounter: -1}); err != nil {
			return err
		}
		if err := tx.DeleteSetupCode(ctx); err != nil {
			return err
		}
		if err := tx.DeleteAllSessions(ctx); err != nil {
			return err
		}
		var err error
		token, err = createSession(ctx, tx, now)
		return err
	})
	if err != nil {
		report(w, err)
		return
	}
	a.setSession(w, token, int(sessionLifetime.Seconds()))
	jsonResponse(w, 201, account{Name: name})
}

func checkSetupCode(ctx context.Context, db *store.Store, digest []byte, now time.Time) error {
	initialized, err := db.HasAdmin(ctx)
	if err != nil {
		return err
	}
	if initialized {
		return issue(409, "already_initialized", "管理员已创建，请登录。")
	}
	valid, err := db.ValidSetupCode(ctx, digest, now.Unix())
	if err != nil {
		return err
	}
	if !valid {
		return issue(401, "invalid_setup_code", "初始化码无效或已过期。请查看容器日志中的最新初始化码，过期后重启容器即可获取新码。")
	}
	return nil
}
