// Command hl deploys the homelab described by the CUE spec in $HL_SPEC, by
// default the working directory.
package cli

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/chainguard-dev/clog"
	"github.com/sethvargo/go-envconfig/v2"
	"github.com/spf13/cobra"

	"github.com/pdeslaur/hl/internal/console"
	"github.com/pdeslaur/hl/internal/transport"
	"github.com/pdeslaur/hl/modules"
)

type config struct {
	// OPAccount is the 1Password account's UUID, or its name in the app's sidebar.
	OPAccount string `env:"OP_ACCOUNT"`
	// SSHAuthSock is the SSH agent used when ~/.ssh/config sets no IdentityAgent.
	SSHAuthSock string `env:"SSH_AUTH_SOCK"`
	// Spec is the directory of the CUE spec.
	Spec string `env:"HL_SPEC, default=."`
	// Cache holds downloaded artifacts; by default hl in the user's cache
	// directory, e.g. ~/Library/Caches/hl.
	Cache string `env:"HL_CACHE"`

	// dial replaces dialHost's SSH connection to the host name in tests.
	dial func(name string) (transport.Conn, error)
}

// Main runs the hl CLI. Custom hl binaries can blank-import third-party
// modules and bastions, then call cli.Main(). The built-in bastions come with
// this package; the standard modules don't.
func Main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	var cfg config
	envconfig.MustProcess(ctx, &cfg)
	if cfg.Cache == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			clog.FromContext(ctx).Error(err.Error())
			os.Exit(1)
		}
		cfg.Cache = filepath.Join(dir, "hl")
	}

	var verbose bool
	root := &cobra.Command{
		Use:           "hl",
		Version:       Version(),
		Short:         "Deploy the homelab described by the CUE spec in $HL_SPEC, by default the working directory",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			level := slog.LevelInfo
			if verbose {
				level = slog.LevelDebug
			}
			// Not clog.New, which wraps the handler: console.Wait looks for its
			// own, to animate a line in place.
			log := clog.NewLogger(slog.New(console.New(os.Stderr, level, console.UseColor(os.Stderr))))
			cmd.SetContext(clog.WithLogger(cmd.Context(), log))
		},
	}
	root.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "log debug messages")

	host := &cobra.Command{Use: "host", Short: "Manage hosts: their own layer, and what runs on them"}
	host.AddCommand(hostPlanCmd(&cfg), hostApplyCmd(&cfg), hostStatusCmd(&cfg), hostDevIDCmd(&cfg), sshProxyCmd(&cfg))
	root.AddCommand(checkCmd(&cfg), planCmd(&cfg), applyCmd(&cfg), statusCmd(&cfg),
		logsCmd(&cfg), execCmd(&cfg), restartCmd(&cfg), stopCmd(&cfg), backupCmd(&cfg), restoreCmd(&cfg), moveCmd(&cfg), removeCmd(&cfg),
		host)
	for _, k := range modules.WorkloadKinds() {
		root.AddCommand(workloadCmd(&cfg, k))
	}

	if err := root.ExecuteContext(ctx); err != nil {
		clog.FromContext(ctx).Error(err.Error())
		os.Exit(1)
	}
}
