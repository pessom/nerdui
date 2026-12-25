// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/oauth2"
)

// Sign-in with GitHub (#99, ADR-0083). GitHub signs users in with OAuth 2.0, not OpenID
// Connect: there is no ID token, so nerdui reads the user and their organizations and teams
// from GitHub's API with the access token.

// Single sign-on providers.
const (
	ProviderOIDC   = "oidc"
	ProviderGitHub = "github"
)

// githubDefaultURL is github.com; GitHub Enterprise Server has its own URL.
const githubDefaultURL = "https://github.com"

// githubMaxPages bounds the pages of organizations and teams read at a sign-in (100 each).
const githubMaxPages = 5

func (c OIDCSettings) github() bool { return c.Provider == ProviderGitHub }

// githubEndpoints returns the OAuth endpoints and the API base of a GitHub URL.
func githubEndpoints(base string) (oauth2.Endpoint, string) {
	base = strings.TrimRight(base, "/")
	if base == "" {
		base = githubDefaultURL
	}
	api := base + "/api/v3"
	if base == githubDefaultURL {
		api = "https://api.github.com"
	}
	return oauth2.Endpoint{
		AuthURL:  base + "/login/oauth/authorize",
		TokenURL: base + "/login/oauth/access_token",
	}, api
}

// githubIdentity exchanges the code and reads the user, and their organizations and teams when
// a group is required: "org" for an organization, "org/team-slug" for a team.
func (s *Service) githubIdentity(ctx context.Context, st storedOIDC, pl pendingLogin, code string) (OIDCIdentity, error) {
	ctx = s.oidcContext(ctx)
	c := st.withDefaults()
	endpoint, api := githubEndpoints(c.Issuer)
	cfg, err := s.oauth2ConfigFor(st, endpoint, pl.callback)
	if err != nil {
		return OIDCIdentity{}, err
	}
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(pl.verifier))
	if err != nil {
		return OIDCIdentity{}, fmt.Errorf("GitHub refused the sign-in: %w", err)
	}
	client := cfg.Client(ctx, tok)
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := githubGet(ctx, client, api+"/user", &user); err != nil {
		return OIDCIdentity{}, err
	}
	if user.ID == 0 || user.Login == "" {
		return OIDCIdentity{}, errors.New("GitHub returned no user")
	}
	id := OIDCIdentity{ID: c.Issuer + " " + strconv.FormatInt(user.ID, 10), Username: user.Login}
	if c.Group == "" {
		return id, nil
	}
	for page := 1; page <= githubMaxPages; page++ {
		var orgs []struct {
			Login string `json:"login"`
		}
		if err := githubGet(ctx, client, fmt.Sprintf("%s/user/orgs?per_page=100&page=%d", api, page), &orgs); err != nil {
			return OIDCIdentity{}, err
		}
		for _, o := range orgs {
			id.Groups = append(id.Groups, strings.ToLower(o.Login))
		}
		if len(orgs) < 100 {
			break
		}
	}
	if strings.Contains(c.Group, "/") {
		for page := 1; page <= githubMaxPages; page++ {
			var teams []struct {
				Slug         string `json:"slug"`
				Organization struct {
					Login string `json:"login"`
				} `json:"organization"`
			}
			if err := githubGet(ctx, client, fmt.Sprintf("%s/user/teams?per_page=100&page=%d", api, page), &teams); err != nil {
				return OIDCIdentity{}, err
			}
			for _, t := range teams {
				id.Groups = append(id.Groups, strings.ToLower(t.Organization.Login+"/"+t.Slug))
			}
			if len(teams) < 100 {
				break
			}
		}
	}
	return id, nil
}

func githubGet(ctx context.Context, client *http.Client, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		p, _ := url.Parse(u)
		return fmt.Errorf("GitHub API %s: %s %s", p.Path, resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}
