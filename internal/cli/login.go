package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// BrowserLogin signs in from the console, whatever it signs people in with:
// single sign-on or a password. open shows an address in a browser; nil when
// there is none here, and the address is then opened on another machine.
func BrowserLogin(ctx context.Context, server string, out io.Writer, open func(string) error) error {
	server, err := serverURL(server)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	var start struct {
		DeviceCode       string `json:"device_code"`
		UserCode         string `json:"user_code"`
		VerificationPath string `json:"verification_path"`
		ExpiresIn        int    `json:"expires_in"`
		Interval         int    `json:"interval"`
	}
	status, err := postJSON(ctx, server+"/api/admin/auth/device", map[string]string{"client": host}, &start)
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return errors.New("this server is older than 0.11.3 and only takes a username and a password: add -u")
	}
	if err != nil {
		return err
	}
	page := server + start.VerificationPath
	_, _ = fmt.Fprintf(out, "Your code: %s\n\n", start.UserCode)
	if open == nil || open(page) != nil {
		_, _ = fmt.Fprintf(out, "Open this page in a browser, on any device:\n  %s\n", page)
	} else {
		_, _ = fmt.Fprintf(out, "Your browser is opening this page:\n  %s\n", page)
	}
	_, _ = fmt.Fprintln(out, "Check that it shows the same code, then approve. Waiting…")

	ctx, cancel := context.WithTimeout(ctx, time.Duration(start.ExpiresIn)*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Duration(max(start.Interval, 1)) * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errors.New("nobody approved in time: run the command again")
			}
			return ctx.Err()
		case <-tick.C:
		}
		var session loginResponse
		status, err := postJSON(ctx, server+"/api/admin/auth/device/token", map[string]string{"device_code": start.DeviceCode}, &session)
		switch {
		case status == http.StatusAccepted, status == 0, status == http.StatusTooManyRequests, status >= 500:
			continue // not yet, or the network blinked: the deadline still holds
		case err != nil:
			return err
		}
		return session.save(server, session.Username, out)
	}
}

type loginResponse struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
	Role         string `json:"role"`
	Username     string `json:"username"`
}

func (r loginResponse) save(server, username string, out io.Writer) error {
	cfg := &Config{Server: server, Token: r.Token, RefreshToken: r.RefreshToken}
	if err := cfg.Save(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Logged in to %s as %s (%s)\n", server, username, r.Role)
	return nil
}

// Login signs in with a password.
func Login(server, username, password string) error {
	server, err := serverURL(server)
	if err != nil {
		return err
	}
	var session loginResponse
	if _, err := postJSON(context.Background(), server+"/api/admin/auth/login",
		map[string]string{"username": username, "password": password}, &session); err != nil {
		return err
	}
	return session.save(server, username, os.Stdout)
}

// serverURL completes an address given without its scheme.
func serverURL(raw string) (string, error) {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s is not the address of a server", raw)
	}
	return u.String(), nil
}

// userAgent names the machine, so that its session can be told from the
// others in the console.
func userAgent() string {
	host, err := os.Hostname()
	if err != nil {
		return "dockyard-cli"
	}
	return "dockyard-cli (" + strings.Map(func(r rune) rune {
		if r > ' ' && r < 0x7f && r != '(' && r != ')' {
			return r
		}
		return '-'
	}, host) + ")"
}

// postJSON returns the status (0 when there was no answer) and decodes a 200.
func postJSON(ctx context.Context, target string, body, into any) (int, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(raw)))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent())
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.StatusCode, json.NewDecoder(resp.Body).Decode(into)
	case http.StatusAccepted:
		return resp.StatusCode, nil
	}
	return resp.StatusCode, apiError(resp)
}

// openBrowser shows an address in the default browser.
func openBrowser(target string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	case "darwin":
		return exec.Command("open", target).Start()
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no display")
	}
	return exec.Command("xdg-open", target).Start()
}
