package contract

import (
	"net/rpc"

	"github.com/hashicorp/go-plugin"
)

// GoogleIntegrationPlugin is a thin plugin.Plugin wrapper for the Google integration.
type GoogleIntegrationPlugin struct {
	Impl Integration
}

func (p *GoogleIntegrationPlugin) Server(*plugin.MuxBroker) (interface{}, error) {
	return &IntegrationRPCServer{Impl: p.Impl}, nil
}

func (p *GoogleIntegrationPlugin) Client(_ *plugin.MuxBroker, c *rpc.Client) (interface{}, error) {
	return &IntegrationRPC{Client: c}, nil
}
