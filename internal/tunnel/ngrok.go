package tunnel

import (
	"context"

	"golang.ngrok.com/ngrok/v2"
)

// Ngrok opens an HTTPS endpoint on ngrok's cloud with the given authtoken. The ngrok agent is
// built in, so nothing else has to be installed on the machine.
func Ngrok(ctx context.Context, o Options) (*Endpoint, error) {
	agent, err := ngrok.NewAgent(
		ngrok.WithAuthtoken(o.Authtoken),
		ngrok.WithClientInfo("swagger-hub", "1.0"),
	)
	if err != nil {
		return nil, err
	}
	opts := []ngrok.EndpointOption{ngrok.WithDescription("Swagger Hub shared responses")}
	if o.Domain != "" {
		opts = append(opts, ngrok.WithURL("https://"+o.Domain))
	}
	ln, err := agent.Listen(ctx, opts...)
	if err != nil {
		_ = agent.Disconnect()
		return nil, err
	}
	return &Endpoint{
		Listener: ln,
		URL:      ln.URL().String(),
		Close: func() error {
			_ = ln.Close()
			return agent.Disconnect()
		},
	}, nil
}
