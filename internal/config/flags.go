// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"fmt"
	"strings"

	"github.com/spf13/pflag"
)

// EnvPrefix is the prefix of environment variables mirroring flags.
const EnvPrefix = "NERDUI_"

// EnvName returns the environment variable for a flag, e.g. "data-dir" -> "NERDUI_DATA_DIR".
func EnvName(flag string) string {
	return EnvPrefix + strings.ToUpper(strings.ReplaceAll(flag, "-", "_"))
}

// BindServeFlags registers the server flags on fs, storing values into c.
// c should be initialized with Default() so flag defaults match.
func BindServeFlags(fs *pflag.FlagSet, c *Config) {
	str := func(p *string, name, usage string) {
		fs.StringVar(p, name, *p, usage+" (env "+EnvName(name)+")")
	}
	BindListenFlags(fs, c)
	str(&c.ContainerdAddress, "address", "containerd socket address")
	str(&c.Namespace, "namespace", "default containerd namespace")
	BindDataDirFlag(fs, c)
	str(&c.StacksDir, "stacks-dir", "directory with compose stacks managed by nerdui (default <data-dir>/stacks)")
	fs.StringSliceVar(&c.StacksScanDirs, "stacks-scan-dirs", c.StacksScanDirs,
		"comma-separated directories scanned for existing compose projects (env "+EnvName("stacks-scan-dirs")+")")
	str(&c.NerdctlPath, "nerdctl-path", "host nerdctl binary")
	fs.BoolVar(&c.SkipNerdctlVersionCheck, "skip-nerdctl-version-check", c.SkipNerdctlVersionCheck,
		"allow a host nerdctl whose major.minor differs from the linked packages (unsupported) (env "+
			EnvName("skip-nerdctl-version-check")+")")
	BindTLSCertFlag(fs, c)
	str(&c.TLSKey, "tls-key", "PEM private key file for --tls-cert")
	fs.StringSliceVar(&c.TLSACMEDomains, "tls-acme-domains", c.TLSACMEDomains,
		"comma-separated domain names to get certificates for from an ACME CA such as Let's Encrypt (env "+
			EnvName("tls-acme-domains")+")")
	str(&c.TLSACMEEmail, "tls-acme-email", "contact email for the ACME account (optional)")
	str(&c.TLSACMECA, "tls-acme-ca", `ACME CA: "production" or "staging" Let's Encrypt, or a directory URL`)
	str(&c.TLSACMEHTTP, "tls-acme-http", `address for ACME HTTP-01 challenges and redirects to HTTPS, e.g. ":80" (default: TLS-ALPN-01 on port 443 only)`)
	str(&c.LogLevel, "log-level", "log level: debug, info, warn, error")
	fs.BoolVar(&c.DisableExec, "disable-exec", c.DisableExec,
		"turn off the web terminal into containers and their files (env "+EnvName("disable-exec")+")")
	str(&c.ScannerImage, "scanner-image", "Trivy image for vulnerability scans, e.g. a mirror (default: the pinned aquasec/trivy)")
	fs.BoolVar(&c.EnableHostShell, "enable-host-shell", c.EnableHostShell,
		"let users with the host:exec permission open a root shell on this host (env "+EnvName("enable-host-shell")+")")
	str(&c.HostRoot, "host-root", "where the host's root filesystem is visible when nerdui runs in a container, e.g. /proc/1/root with --pid=host; host programs run chrooted there (set by the image)")
	fs.BoolVar(&c.NoLocalEnvironment, "no-local-environment", c.NoLocalEnvironment,
		"manage remote environments only: no local environment, no containerd needed (env "+EnvName("no-local-environment")+")")
	fs.StringSliceVar(&c.TrustedProxies, "trusted-proxies", c.TrustedProxies,
		"comma-separated IPs or CIDRs of reverse proxies whose X-Forwarded-For/-Proto/-Host headers are trusted (env "+
			EnvName("trusted-proxies")+")")
	BindSecretKeyFlag(fs, c)
	str(&c.BasePath, "base-path", "path prefix to serve nerdui under behind a reverse proxy, e.g. /nerdui (default: none)")
	fs.DurationVar(&c.AuditRetention, "audit-retention", c.AuditRetention,
		"how long the audit log is kept, e.g. 2160h; 0 keeps it forever (env "+EnvName("audit-retention")+")")
	fs.DurationVar(&c.EventsRetention, "events-retention", c.EventsRetention,
		"how long the event history is kept, e.g. 168h; 0 disables it (env "+EnvName("events-retention")+")")
}

// BindSecretKeyFlag registers --secret-key-file (shared by serve and admin restore).
func BindSecretKeyFlag(fs *pflag.FlagSet, c *Config) {
	fs.StringVar(&c.SecretKeyFile, "secret-key-file", c.SecretKeyFile,
		"file with the key that encrypts stack variables in the database, created when missing (default <data-dir>/secret.key) (env "+
			EnvName("secret-key-file")+")")
}

// BindListenFlags registers --listen and --tls (shared by serve and healthcheck).
func BindListenFlags(fs *pflag.FlagSet, c *Config) {
	fs.StringVar(&c.Listen, "listen", c.Listen, "address to listen on (env "+EnvName("listen")+")")
	fs.BoolVar(&c.TLS, "tls", c.TLS,
		"serve HTTPS; set --tls=false only behind a TLS-terminating reverse proxy (env "+EnvName("tls")+")")
}

// BindTLSCertFlag registers --tls-cert (shared by serve and healthcheck).
func BindTLSCertFlag(fs *pflag.FlagSet, c *Config) {
	fs.StringVar(&c.TLSCert, "tls-cert", c.TLSCert,
		"PEM certificate file (default: self-signed in <data-dir>/tls) (env "+EnvName("tls-cert")+")")
}

// BindDataDirFlag registers only --data-dir (shared by serve and admin commands).
func BindDataDirFlag(fs *pflag.FlagSet, c *Config) {
	fs.StringVar(&c.DataDir, "data-dir", c.DataDir, "directory for nerdui state (env "+EnvName("data-dir")+")")
}

// ApplyEnv sets every flag that was not given on the command line from its NERDUI_*
// environment variable, if present. lookup is usually os.LookupEnv.
func ApplyEnv(fs *pflag.FlagSet, lookup func(string) (string, bool)) error {
	var firstErr error
	fs.VisitAll(func(f *pflag.Flag) {
		if firstErr != nil || f.Changed || f.Name == "help" {
			return
		}
		name := EnvName(f.Name)
		v, ok := lookup(name)
		if !ok {
			return
		}
		if err := fs.Set(f.Name, v); err != nil {
			firstErr = fmt.Errorf("%s=%q: %w", name, v, err)
		}
	})
	return firstErr
}
