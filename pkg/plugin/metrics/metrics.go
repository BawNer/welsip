package metrics

import "github.com/BawNer/welsip/pkg/plugin"

// Plugin enables Prometheus /metrics exposition and automatic per-route HTTP latency/status
// instrumentation in transport plugins such as httpstd.
type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (p *Plugin) Name() string { return "metrics" }

func (p *Plugin) BlockTypes() []string { return nil }

func (p *Plugin) Generate(ctx *plugin.Context) (*plugin.Output, error) {
	return &plugin.Output{}, nil
}
