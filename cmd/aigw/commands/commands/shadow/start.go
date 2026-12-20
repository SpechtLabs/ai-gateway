package shadow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
)

// startConfig holds the flags.
type startConfig struct {
	options  *options
	tag      string
	sample   string
	duration time.Duration
	policies string
}

func newStartCommand(opts *options) *cobra.Command {
	cfg := &startConfig{options: opts, duration: time.Hour}
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start copying requests to a candidate, or comparing policies",
		Long: "Start a run. For the time of `--for`, the gateway decides a share of its real\n" +
			"requests a second time, with the candidate's configuration or with the policies\n" +
			"you pass, and notes where the two decisions differ. Nobody's request changes,\n" +
			"and no provider is called twice.\n\n" +
			"`aigw shadow report` shows the differences once requests have come in.",
		Example: "  aigw shadow start --tag candidate --sample 10% --for 1h\n" +
			"  aigw shadow start --policies ./policies --for 1h",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runStart(cmd, cfg) },
	}

	cmd.Flags().StringVar(&cfg.tag, "tag", "", "name of the candidate, one of shadow.candidates in the configuration")
	cmd.Flags().StringVar(&cfg.sample, "sample", "10%", "share of requests to copy")
	cmd.Flags().Var((*support.Span)(&cfg.duration), "for", "how long the run goes on before it stops by itself, such as 30m or 2h")
	cmd.Flags().StringVar(&cfg.policies, "policies", "", "directory of policies to compare with the live ones, on every request")

	return cmd
}

func runStart(cmd *cobra.Command, cfg *startConfig) error {
	if (cfg.tag == "") == (cfg.policies == "") {
		return support.Usage("`aigw shadow start` needs to know what to compare: a candidate or a directory of policies, and not both.",
			"Pass `--tag` with the name of a candidate in `shadow.candidates`.", "Or pass `--policies` with a directory of policies.", "Run `aigw shadow start --help` for examples.")
	}

	percent, parseErr := strconv.ParseFloat(strings.TrimSuffix(cfg.sample, "%"), 64)
	if parseErr != nil {
		return support.Usage(fmt.Sprintf("The sample %q is no share of requests.", cfg.sample), "Use a value such as `--sample 10%`.")
	}

	order := admin.ShadowOrder{Tag: cfg.tag, Mode: shadow.ModeReplay, SamplePercent: percent, DurationSeconds: int64(cfg.duration.Seconds())}

	if cfg.policies != "" {
		packed, packErr := policy.Pack(cfg.policies)
		if packErr != nil {
			return packErr
		}

		order.Tag, order.Policies, order.SamplePercent = shadow.TagPolicies, packed, 100
	}

	client, clientErr := cfg.options.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	run, startErr := client.StartShadow(cmd.Context(), order)
	if startErr != nil {
		return startErr
	}

	if emitErr := support.Emit(cmd, run, fmt.Sprintf("Started %s, ends at %s.", run.ID, run.EndsAt.Local().Format(time.DateTime))); emitErr != nil {
		return emitErr
	}

	return nil
}
