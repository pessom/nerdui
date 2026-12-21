// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestDeviceSignIn: a client gets codes, polls while the user has not approved, and gets an
// API key of the approving user once; refusals, expiry and fast polling are reported (#88).
func TestDeviceSignIn(t *testing.T) {
	e := newEnv(t, true)
	c := keyServer(t, e)
	e.setupAdmin(t)
	loginAdmin(t, c)
	bare := newClientFor(t, c)

	start := func() DeviceCodes {
		t.Helper()
		resp, b := bare.do(http.MethodPost, "/api/v1/auth/device", `{"client":"nerduictl","host":"laptop\n"}`, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("start: %d %s", resp.StatusCode, b)
		}
		var d DeviceCodes
		_ = json.Unmarshal([]byte(b), &d)
		if d.DeviceCode == "" || len(d.UserCode) != 9 || d.VerificationPath != "device?code="+d.UserCode || d.Interval != 5 {
			t.Fatalf("codes %+v", d)
		}
		return d
	}
	poll := func(d DeviceCodes) (int, string) {
		t.Helper()
		resp, b := bare.do(http.MethodPost, "/api/v1/auth/device/token", `{"deviceCode":"`+d.DeviceCode+`"}`, nil)
		if resp.StatusCode != http.StatusOK {
			return resp.StatusCode, errCode(t, b)
		}
		var out struct{ Key string }
		_ = json.Unmarshal([]byte(b), &out)
		return resp.StatusCode, out.Key
	}

	d := start()
	if code, got := poll(d); code != http.StatusBadRequest || got != "authorization_pending" {
		t.Errorf("first poll = %d %s", code, got)
	}
	if _, got := poll(d); got != "slow_down" {
		t.Errorf("fast poll = %s", got)
	}
	e.clock.Add(5 * time.Second)

	// The approval page: a session only, not a key, and the code in any case.
	resp, b := c.do(http.MethodGet, "/api/v1/auth/device/"+strings.ToLower(d.UserCode), "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(b, `"client":"nerduictl"`) || !strings.Contains(b, `"host":"laptop"`) {
		t.Fatalf("get: %d %s", resp.StatusCode, b)
	}
	if resp, _ := bare.do(http.MethodGet, "/api/v1/auth/device/"+d.UserCode, "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("get without a session: %d", resp.StatusCode)
	}
	resp, b = c.do(http.MethodPost, "/api/v1/auth/device/"+d.UserCode+"/approve", `{"readOnly":true}`, nil)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(b, `"name":"nerduictl on laptop"`) || strings.Contains(b, `"key"`) {
		t.Fatalf("approve: %d %s", resp.StatusCode, b)
	}
	// Approved once.
	if resp, _ := c.do(http.MethodPost, "/api/v1/auth/device/"+d.UserCode+"/approve", `{}`, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("second approve: %d", resp.StatusCode)
	}
	code, key := poll(d)
	if code != http.StatusOK || !strings.HasPrefix(key, APIKeyPrefix) {
		t.Fatalf("poll after approval = %d %s", code, key)
	}
	auth := map[string]string{"Authorization": "Bearer " + key}
	if resp, _ := bare.do(http.MethodGet, "/api/v1/things", "", auth); resp.StatusCode != http.StatusNoContent {
		t.Errorf("read with the device key: %d", resp.StatusCode)
	}
	if resp, _ := bare.do(http.MethodPost, "/api/v1/things", "", auth); resp.StatusCode != http.StatusForbidden {
		t.Errorf("write with the read-only device key: %d", resp.StatusCode)
	}
	// Handed out once.
	if _, got := poll(d); got != "expired_token" {
		t.Errorf("poll after the key = %s", got)
	}
	// A key cannot approve.
	d2 := start()
	if resp, _ := bare.do(http.MethodPost, "/api/v1/auth/device/"+d2.UserCode+"/approve", `{}`, auth); resp.StatusCode != http.StatusForbidden {
		t.Errorf("approve with a key: %d", resp.StatusCode)
	}

	// Refused.
	if resp, b := c.do(http.MethodPost, "/api/v1/auth/device/"+d2.UserCode+"/deny", "", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("deny: %d %s", resp.StatusCode, b)
	}
	if _, got := poll(d2); got != "access_denied" {
		t.Errorf("poll after deny = %s", got)
	}

	// Expired.
	d3 := start()
	e.clock.Add(deviceTTL)
	if resp, _ := c.do(http.MethodGet, "/api/v1/auth/device/"+d3.UserCode, "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("get expired: %d", resp.StatusCode)
	}
	if _, got := poll(d3); got != "expired_token" {
		t.Errorf("poll expired = %s", got)
	}

	// Bad requests and the per-address limit.
	if resp, _ := bare.do(http.MethodPost, "/api/v1/auth/device", `{"client":" "}`, nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("start without a client: %d", resp.StatusCode)
	}
	for range maxDevicesPerIP {
		start()
	}
	if resp, _ := bare.do(http.MethodPost, "/api/v1/auth/device", `{"client":"x"}`, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("start over the limit: %d", resp.StatusCode)
	}
}

func TestUserCode(t *testing.T) {
	for range 100 {
		c := newUserCode()
		if normalizeUserCode(formatUserCode(c)) != c || normalizeUserCode(strings.ToLower(c)) != c {
			t.Fatalf("code %q does not round-trip", c)
		}
	}
	for _, bad := range []string{"", "BCDF-GHJ", "BCDF-GHJA", "BCDF-GHJK-L"} {
		if normalizeUserCode(bad) != "" {
			t.Errorf("normalize(%q) accepted", bad)
		}
	}
}
