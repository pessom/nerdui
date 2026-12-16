// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package deploypolicy keeps what may be deployed on each environment (ADR-0077): the images
// allowed (#95), set for every environment and overridden per environment. The server keeps
// the settings and hands each agent the policy of its environment; the agent checks it before
// pulling images and creating containers or stacks, its own automatic work included.
package deploypolicy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pessom/nerdui/internal/imagepolicy"
	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/store/db"
)

// Settings keys.
const (
	keyGlobal    = "deploy-policy"
	keyEnvPrefix = "deploy-policy:env:"
	// keyEffective is the policy an agent got from the server.
	keyEffective = "deploy-policy:effective"
)

// Global is the policy of every environment that does not override it.
type Global struct {
	// AllowedImages are image patterns (imagepolicy.Policy); empty allows every image.
	AllowedImages []string `json:"allowedImages"`
	// ForbidPrivileged refuses options that give power over the host (#81), even to callers
	// with containers:privileged.
	ForbidPrivileged bool `json:"forbidPrivileged"`
}

// Override is an environment's own policy.
type Override struct {
	// AllowedImages replace the global ones; empty allows every image on this environment.
	AllowedImages []string `json:"allowedImages"`
	// ForbidPrivileged replaces the global setting.
	ForbidPrivileged bool `json:"forbidPrivileged"`
}

// Effective is the policy that applies on an environment.
type Effective struct {
	AllowedImages    []string `json:"allowedImages"`
	ForbidPrivileged bool     `json:"forbidPrivileged"`
	// Overridden is set when the environment has its own policy.
	Overridden bool `json:"overridden"`
}

// Images returns the image allowlist.
func (e Effective) Images() imagepolicy.Policy { return imagepolicy.Policy{Allowed: e.AllowedImages} }

// Store is the settings store.
type Store interface {
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, arg db.SetSettingParams) error
	DeleteSetting(ctx context.Context, key string) (int64, error)
}

// Service reads and writes the policies.
type Service struct {
	Store Store
	// Agent makes the service an agent's: Effective returns what the server handed it.
	Agent bool
}

func (s *Service) get(ctx context.Context, key string, v any) (bool, error) {
	raw, err := s.Store.GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return false, fmt.Errorf("setting %s: %w", key, err)
	}
	return true, nil
}

func (s *Service) set(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, db.SetSettingParams{Key: key, Value: string(b), Now: time.Now().Unix()})
}

// Global returns the policy of every environment.
func (s *Service) Global(ctx context.Context) (Global, error) {
	g := Global{AllowedImages: []string{}}
	if _, err := s.get(ctx, keyGlobal, &g); err != nil {
		return g, err
	}
	if g.AllowedImages == nil {
		g.AllowedImages = []string{}
	}
	return g, nil
}

// SetGlobal validates and stores the global policy, returning it normalized.
func (s *Service) SetGlobal(ctx context.Context, g Global) (Global, error) {
	images, err := imagepolicy.Normalize(g.AllowedImages)
	if err != nil {
		return g, err
	}
	g.AllowedImages = images
	return g, s.set(ctx, keyGlobal, g)
}

// Override returns an environment's own policy, if it has one.
func (s *Service) Override(ctx context.Context, env string) (Override, bool, error) {
	o := Override{AllowedImages: []string{}}
	ok, err := s.get(ctx, keyEnvPrefix+env, &o)
	if o.AllowedImages == nil {
		o.AllowedImages = []string{}
	}
	return o, ok, err
}

// SetOverride validates and stores an environment's own policy, returning it normalized.
func (s *Service) SetOverride(ctx context.Context, env string, o Override) (Override, error) {
	images, err := imagepolicy.Normalize(o.AllowedImages)
	if err != nil {
		return o, err
	}
	o.AllowedImages = images
	return o, s.set(ctx, keyEnvPrefix+env, o)
}

// DeleteOverride makes an environment follow the global policy again; also called when the
// environment is removed.
func (s *Service) DeleteOverride(ctx context.Context, env string) error {
	_, err := s.Store.DeleteSetting(ctx, keyEnvPrefix+env)
	return err
}

// Effective returns the policy of an environment: on an agent, the one the server handed it.
func (s *Service) Effective(ctx context.Context, env string) (Effective, error) {
	if s.Agent {
		e := Effective{AllowedImages: []string{}}
		_, err := s.get(ctx, keyEffective, &e)
		return e, err
	}
	o, ok, err := s.Override(ctx, env)
	if err != nil {
		return Effective{}, err
	}
	if ok {
		return Effective{AllowedImages: o.AllowedImages, ForbidPrivileged: o.ForbidPrivileged, Overridden: true}, nil
	}
	g, err := s.Global(ctx)
	if err != nil {
		return Effective{}, err
	}
	return Effective{AllowedImages: g.AllowedImages, ForbidPrivileged: g.ForbidPrivileged}, nil
}

// Receive stores the policy the server handed an agent.
func (s *Service) Receive(ctx context.Context, e Effective) error {
	images, err := imagepolicy.Normalize(e.AllowedImages)
	if err != nil {
		return err
	}
	e.AllowedImages = images
	return s.set(ctx, keyEffective, e)
}

// Guard returns the runtime check of the environment env() names (runtime.WithGuard): the
// allowed images, then the options that give power over the host, found by chk (ADR-0078).
func (s *Service) Guard(env func() string, chk privileged.Checker) runtime.Guard {
	return func(ctx context.Context, d runtime.Deployment) error {
		e, err := s.Effective(ctx, env())
		if err != nil {
			return fmt.Errorf("deploy policy: %w", err)
		}
		if err := e.Images().CheckAll(d.Images); err != nil {
			return err
		}
		return checkPrivileged(ctx, e, chk, d)
	}
}
