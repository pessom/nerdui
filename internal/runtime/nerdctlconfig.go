// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/containerd/nerdctl/v2/pkg/config"
	ncdefaults "github.com/containerd/nerdctl/v2/pkg/defaults"
	"github.com/pelletier/go-toml/v2"

	"github.com/pessom/nerdui/internal/hostroot"
)

// LoadNerdctlConfig reads nerdctl.toml exactly like the nerdctl CLI does ($NERDCTL_TOML or
// the platform default, e.g. /etc/nerdctl/nerdctl.toml) so nerdui uses the same data root
// and CNI paths as the CLI. A missing file yields nerdctl's defaults. When nerdui runs in a
// container, the file and the defaults are the host's (#145).
func LoadNerdctlConfig() (*config.Config, string, error) {
	path, file := NerdctlTOML()
	defaults := func() *config.Config {
		cfg := config.New()
		if hostroot.Dir() != "" {
			cfg.CNIPath = hostCNIPath()
		}
		return cfg
	}
	cfg := defaults()
	f, err := os.Open(file) //nolint:gosec // G304: nerdctl's own config path
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return cfg, path, nil
	case err != nil:
		return cfg, path, err
	}
	defer func() { _ = f.Close() }()
	if err := toml.NewDecoder(f).DisallowUnknownFields().Decode(cfg); err != nil {
		return defaults(), path, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, path, nil
}

// NerdctlTOML returns the nerdctl.toml path ($NERDCTL_TOML or the default) and where nerdui
// reads it: the host's file when nerdui runs in a container (#145).
func NerdctlTOML() (path, file string) {
	if v, ok := os.LookupEnv("NERDCTL_TOML"); ok {
		return v, v
	}
	path = ncdefaults.NerdctlTOML()
	return path, hostroot.Path(path)
}

// cniCandidates are where nerdctl looks for CNI plugins of a rootful host, in its order
// (defaults.CNIPath); the first existing directory wins.
var cniCandidates = []string{
	"/opt/cni/bin",
	"/usr/local/libexec/cni",
	"/usr/local/lib/cni",
	"/home/linuxbrew/.linuxbrew/opt/cni-plugins/bin",
	"/usr/libexec/cni",
	"/usr/lib/cni",
}

// hostCNIPath is the CNI plugin directory nerdctl picks on the host.
func hostCNIPath() string {
	for _, d := range cniCandidates {
		if _, err := hostroot.Stat(d); err == nil {
			return d
		}
	}
	return cniCandidates[0]
}
