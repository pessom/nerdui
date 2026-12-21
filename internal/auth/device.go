// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Device sign-in (#88, ADR-0080) lets a command-line client get an API key without the user
// pasting one, like the OAuth 2.0 device authorization grant (RFC 8628): the client asks for a
// code pair, the user opens nerdui in a browser, checks the user code and approves, and the
// client, polling with its device code, receives a new API key of that user.

const (
	deviceTTL       = 10 * time.Minute
	deviceInterval  = 5 * time.Second
	maxDevices      = 100
	maxDevicesPerIP = 5
	maxDeviceField  = 64
	// userCodeAlphabet has no vowels (no words) and no look-alikes (0/O, 1/I).
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeLen      = 8
)

// Errors of device sign-in. The polling ones keep the RFC 8628 names, which clients know.
var (
	ErrDevicePending  = errors.New("authorization_pending")
	ErrDeviceSlowDown = errors.New("slow_down")
	ErrDeviceExpired  = errors.New("expired_token")
	ErrDeviceDenied   = errors.New("access_denied")
	ErrDeviceNotFound = errors.New("unknown or expired code")
	ErrDeviceInvalid  = errors.New("invalid device sign-in request")
)

// DeviceRequest is a pending device sign-in as the approving user sees it. Keep in sync with
// api/openapi.yaml.
type DeviceRequest struct {
	UserCode  string    `json:"userCode"`
	Client    string    `json:"client"`
	Host      string    `json:"host,omitempty"`
	ClientIP  string    `json:"clientIp,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// DeviceCodes is the answer to a client starting a device sign-in.
type DeviceCodes struct {
	DeviceCode string `json:"deviceCode"`
	UserCode   string `json:"userCode"`
	// VerificationPath is the page that approves the code, relative to nerdui's root.
	VerificationPath string `json:"verificationPath"`
	ExpiresIn        int    `json:"expiresIn"`
	Interval         int    `json:"interval"`
}

type device struct {
	req      DeviceRequest
	devHash  string
	lastPoll time.Time
	denied   bool
	key      string // the API key, once approved; handed out once
}

type devices struct {
	mu     sync.Mutex
	byUser map[string]*device // by normalized user code
}

func (d *devices) prune(now time.Time) {
	for k, v := range d.byUser {
		if !now.Before(v.req.ExpiresAt) {
			delete(d.byUser, k)
		}
	}
}

// normalizeUserCode drops separators and case: "bcdf-ghjk" is "BCDFGHJK".
func normalizeUserCode(code string) string {
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if len(code) != userCodeLen || strings.Trim(code, userCodeAlphabet) != "" {
		return ""
	}
	return code
}

func newUserCode() string {
	b := make([]byte, userCodeLen)
	_, _ = rand.Read(b)
	for i := range b {
		// 256 is not a multiple of 20; the bias (6 of 256) does not matter for a short-lived
		// code that needs a signed-in user to approve.
		b[i] = userCodeAlphabet[int(b[i])%len(userCodeAlphabet)]
	}
	return string(b)
}

func formatUserCode(code string) string { return code[:4] + "-" + code[4:] }

func cleanField(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	for len(s) > maxDeviceField {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// StartDevice begins a device sign-in for a client (its name and host are shown to the user).
func (s *Service) StartDevice(client, host, clientIP string) (DeviceCodes, error) {
	client, host = cleanField(client), cleanField(host)
	if client == "" {
		return DeviceCodes{}, ErrDeviceInvalid
	}
	now := s.opts.Now()
	d := &s.devices
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.byUser == nil {
		d.byUser = map[string]*device{}
	}
	d.prune(now)
	perIP := 0
	for _, v := range d.byUser {
		if v.req.ClientIP == clientIP {
			perIP++
		}
	}
	if len(d.byUser) >= maxDevices || perIP >= maxDevicesPerIP {
		return DeviceCodes{}, &RateLimitedError{RetryAfter: deviceInterval}
	}
	code := newUserCode()
	for d.byUser[code] != nil {
		code = newUserCode()
	}
	devCode := randomToken(32)
	d.byUser[code] = &device{
		req: DeviceRequest{
			UserCode: formatUserCode(code), Client: client, Host: host, ClientIP: clientIP,
			CreatedAt: now, ExpiresAt: now.Add(deviceTTL),
		},
		devHash: string(hashToken(devCode)),
	}
	return DeviceCodes{
		DeviceCode: devCode, UserCode: formatUserCode(code),
		VerificationPath: "device?code=" + formatUserCode(code),
		ExpiresIn:        int(deviceTTL / time.Second), Interval: int(deviceInterval / time.Second),
	}, nil
}

// lookupDevice returns the pending sign-in of a user code; the caller holds the lock.
func (s *Service) lookupDevice(userCode string) (*device, error) {
	code := normalizeUserCode(userCode)
	d := s.devices.byUser[code]
	if code == "" || d == nil || !s.opts.Now().Before(d.req.ExpiresAt) || d.denied || d.key != "" {
		return nil, ErrDeviceNotFound
	}
	return d, nil
}

// Device returns a pending device sign-in for the approval page.
func (s *Service) Device(userCode string) (DeviceRequest, error) {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	d, err := s.lookupDevice(userCode)
	if err != nil {
		return DeviceRequest{}, err
	}
	return d.req, nil
}

// ApproveDevice creates the API key of a device sign-in for a user; the client gets it with
// its next poll.
func (s *Service) ApproveDevice(ctx context.Context, userID int64, userCode string, o KeyOptions) (APIKey, error) {
	s.devices.mu.Lock()
	d, err := s.lookupDevice(userCode)
	s.devices.mu.Unlock()
	if err != nil {
		return APIKey{}, err
	}
	name := d.req.Client
	if d.req.Host != "" {
		name += " on " + d.req.Host
	}
	if utf8.RuneCountInString(name) > maxAPIKeyName {
		name = string([]rune(name)[:maxAPIKeyName])
	}
	k, token, err := s.CreateAPIKey(ctx, userID, name, o)
	if err != nil {
		return APIKey{}, err
	}
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	// Approved twice at once, or expired meanwhile: keep the first, drop this key.
	if cur, err := s.lookupDevice(userCode); err != nil || cur != d {
		_ = s.DeleteAPIKey(ctx, userID, k.ID)
		return APIKey{}, ErrDeviceNotFound
	}
	d.key = token
	return k, nil
}

// DenyDevice refuses a device sign-in; the client's next poll learns it.
func (s *Service) DenyDevice(userCode string) error {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	d, err := s.lookupDevice(userCode)
	if err != nil {
		return err
	}
	d.denied = true
	return nil
}

// PollDevice is the client's poll: the API key once approved, otherwise an error naming the
// state (ErrDevicePending, ErrDeviceSlowDown, ErrDeviceExpired, ErrDeviceDenied).
func (s *Service) PollDevice(deviceCode string) (string, error) {
	h := string(hashToken(deviceCode))
	now := s.opts.Now()
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	for code, d := range s.devices.byUser {
		if d.devHash != h {
			continue
		}
		switch {
		case !now.Before(d.req.ExpiresAt):
			delete(s.devices.byUser, code)
			return "", ErrDeviceExpired
		case d.denied:
			delete(s.devices.byUser, code)
			return "", ErrDeviceDenied
		case d.key != "":
			delete(s.devices.byUser, code)
			return d.key, nil
		case !d.lastPoll.IsZero() && now.Sub(d.lastPoll) < deviceInterval-time.Second:
			d.lastPoll = now
			return "", ErrDeviceSlowDown
		}
		d.lastPoll = now
		return "", ErrDevicePending
	}
	return "", ErrDeviceExpired
}
