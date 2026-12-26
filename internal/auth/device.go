package auth

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/labstack/echo/v4"
)

// `dockyard-cli login` signs in through the browser, in the manner of the
// OAuth device flow (RFC 8628): the CLI gets a pair of codes, shows the short
// one, and polls with the long one while the account approves the short one in
// the console. The console signs people in as it always does, so this works
// with any identity provider without it knowing about the CLI.
//
// Requests live in memory: Dockyard runs as one replica, and a restart only
// means running the command again.

const (
	deviceTTL      = 10 * time.Minute
	devicePoll     = 2 * time.Second
	maxDevices     = 1000
	maxClientName  = 64
	userCodeLength = 8
	// No vowels, so no words, and nothing that reads like something else.
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
)

type deviceState int

const (
	devicePending deviceState = iota
	deviceApproved
	deviceDenied
)

type deviceLogin struct {
	userCode string
	client   string // what the CLI says of its machine: unverified
	ip       string
	created  time.Time
	state    deviceState
	username string // who approved
}

type deviceLogins struct {
	mu     sync.Mutex
	byCode map[string]*deviceLogin // by hash of the device code
}

var errTooManyDevices = errors.New("too many sign-ins are waiting: try again in a few minutes")

// prune drops the expired requests. The caller holds mu.
func (d *deviceLogins) prune() {
	for k, v := range d.byCode {
		if time.Since(v.created) > deviceTTL {
			delete(d.byCode, k)
		}
	}
}

func (d *deviceLogins) start(client, ip string) (deviceCode, userCode string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prune()
	if d.byCode == nil {
		d.byCode = map[string]*deviceLogin{}
	}
	if len(d.byCode) >= maxDevices {
		return "", "", errTooManyDevices
	}
	for userCode == "" || d.find(userCode) != nil {
		userCode = newUserCode()
	}
	deviceCode = randomHex(32)
	d.byCode[hashToken(deviceCode)] = &deviceLogin{userCode: userCode, client: client, ip: ip, created: time.Now()}
	return deviceCode, userCode, nil
}

func (d *deviceLogins) find(userCode string) *deviceLogin {
	for _, v := range d.byCode {
		if v.userCode == userCode {
			return v
		}
	}
	return nil
}

// pending returns a copy of the request waiting under userCode.
func (d *deviceLogins) pending(userCode string) (deviceLogin, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prune()
	if v := d.find(normalizeUserCode(userCode)); v != nil && v.state == devicePending {
		return *v, true
	}
	return deviceLogin{}, false
}

// decide answers a waiting request, once.
func (d *deviceLogins) decide(userCode, username string, state deviceState) (deviceLogin, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prune()
	v := d.find(normalizeUserCode(userCode))
	if v == nil || v.state != devicePending {
		return deviceLogin{}, false
	}
	v.state, v.username = state, username
	return *v, true
}

// poll reports where a request stands. An answered one is given out once.
func (d *deviceLogins) poll(deviceCode string) (deviceLogin, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prune()
	key := hashToken(deviceCode)
	v, ok := d.byCode[key]
	if !ok {
		return deviceLogin{}, false
	}
	if v.state != devicePending {
		delete(d.byCode, key)
	}
	return *v, true
}

func newUserCode() string {
	out := make([]byte, 0, userCodeLength)
	b := make([]byte, 1)
	for len(out) < userCodeLength {
		_, _ = rand.Read(b)
		// Above the last multiple of the alphabet's length, letters would not
		// be equally likely.
		if int(b[0]) < 256-256%len(userCodeAlphabet) {
			out = append(out, userCodeAlphabet[int(b[0])%len(userCodeAlphabet)])
		}
	}
	return string(out)
}

// normalizeUserCode forgives how a code is typed: case, dash, spaces.
func normalizeUserCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r
		}
		return -1
	}, strings.ToUpper(code))
}

func formatUserCode(code string) string { return code[:4] + "-" + code[4:] }

// clientName keeps what is safe to show of the name the CLI gives.
func clientName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name))
	if runes := []rune(name); len(runes) > maxClientName {
		name = string(runes[:maxClientName])
	}
	return name
}

// StartDeviceLogin — POST /api/admin/auth/device (public)
func (m *Manager) StartDeviceLogin(c echo.Context) error {
	var body struct {
		Client string `json:"client"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	deviceCode, userCode, err := m.devices.start(clientName(body.Client), c.RealIP())
	if err != nil {
		slog.Warn("cli sign-in: refused", "err", err)
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, map[string]any{
		"device_code": deviceCode, "user_code": formatUserCode(userCode),
		// The CLI knows the address it reached; the server may not.
		"verification_path": "/cli?code=" + formatUserCode(userCode),
		"expires_in":        int(deviceTTL.Seconds()), "interval": int(devicePoll.Seconds()),
	})
}

// PollDeviceLogin — POST /api/admin/auth/device/token (public): the session
// once approved. The device code is too long to guess.
func (m *Manager) PollDeviceLogin(c echo.Context) error {
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if err := c.Bind(&body); err != nil || body.DeviceCode == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "device_code required"})
	}
	login, ok := m.devices.poll(body.DeviceCode)
	switch {
	case !ok:
		return c.JSON(http.StatusGone, map[string]string{"error": "the code has expired: run the command again"})
	case login.state == deviceDenied:
		return c.JSON(http.StatusForbidden, map[string]string{"error": "the sign-in was refused in the console"})
	case login.state == devicePending:
		return c.JSON(http.StatusAccepted, map[string]string{"status": "pending"})
	}
	// The account may have gone since it approved.
	u, err := m.users.GetUser(login.username)
	if err != nil {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "account no longer exists"})
	}
	resp, err := m.issueSession(c, u)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "session creation failed"})
	}
	m.auditRecord(u.Username, "login", c.RealIP(), "success", "cli "+login.client)
	resp["username"] = u.Username
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, resp)
}

var errNoDevice = map[string]string{"error": "no sign-in is waiting under this code"}

// DeviceLogin — GET /api/admin/auth/device?code=
func (m *Manager) DeviceLogin(c echo.Context) error {
	login, ok := m.devices.pending(c.QueryParam("code"))
	if !ok {
		return c.JSON(http.StatusNotFound, errNoDevice)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"user_code": formatUserCode(login.userCode), "client": login.client, "ip": login.ip,
		"created_at": login.created.UTC().Format(time.RFC3339),
	})
}

// DecideDeviceLogin — POST /api/admin/auth/device/decision
func (m *Manager) DecideDeviceLogin(c echo.Context) error {
	p, ok := CurrentPrincipal(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
	}
	var body struct {
		Code    string `json:"code"`
		Approve bool   `json:"approve"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	state, result := deviceDenied, "refused"
	if body.Approve {
		state, result = deviceApproved, "approved"
	}
	login, ok := m.devices.decide(body.Code, p.Username, state)
	if !ok {
		return c.JSON(http.StatusNotFound, errNoDevice)
	}
	m.auditRecord(p.Username, "cli-login", c.RealIP(), "success", result+" "+login.client+" from "+login.ip)
	return c.JSON(http.StatusOK, map[string]string{"status": result})
}
