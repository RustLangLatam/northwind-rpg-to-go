// Package peers holds the gRPC clients of the services NW400R's neighbours run as:
// nw300r (supplier maintenance) and nw500r (code table maintenance).
//
// PORT-NOTE: [The program's own source never calls a peer program] NW400R reads the supplier names and the
// category descriptions straight from SUPMST and CODTBL (owned by NW300R and NW500R), so the port reads the
// same tables through db2access; these typed clients are the wired routes to the two services (address from
// NW300R_GRPC_ADDR and NW500R_GRPC_ADDR) for the operational couplings of the migration plan, and no screen
// path calls them.
package peers

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"milton_prism/core/shared/domainerr"
	nw300r "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	nw500r "milton_prism/pkg/pb/gen/milton_prism/services/nw500r/v1"
)

// Config holds the peer addresses (NW300R_GRPC_ADDR, NW500R_GRPC_ADDR).
type Config struct {
	Nw300rAddr string
	Nw500rAddr string
}

// Clients are the dialled peers. A peer whose address is not configured is not dialled and
// every call to it fails with Unavailable.
type Clients struct {
	conns  []*grpc.ClientConn
	nw300r nw300r.Nw300RServiceClient
	nw500r nw500r.Nw500RServiceClient
}

// New creates the clients; grpc.NewClient does not connect until the first call.
func New(cfg Config) (*Clients, error) {
	c := &Clients{}
	creds := grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12}))
	if cfg.Nw300rAddr != "" {
		conn, err := grpc.NewClient(cfg.Nw300rAddr, creds)
		if err != nil {
			return nil, fmt.Errorf("peers: nw300r client: %w", err)
		}
		c.conns = append(c.conns, conn)
		c.nw300r = nw300r.NewNw300RServiceClient(conn)
	}
	if cfg.Nw500rAddr != "" {
		conn, err := grpc.NewClient(cfg.Nw500rAddr, creds)
		if err != nil {
			_ = c.Close(context.Background())
			return nil, fmt.Errorf("peers: nw500r client: %w", err)
		}
		c.conns = append(c.conns, conn)
		c.nw500r = nw500r.NewNw500RServiceClient(conn)
	}
	return c, nil
}

// Close closes every connection.
func (c *Clients) Close(context.Context) error {
	var errs []error
	for _, conn := range c.conns {
		errs = append(errs, conn.Close())
	}
	c.conns = nil
	return errors.Join(errs...)
}

// Nw300r calls NW300R's program rpc and returns its status.
func (c *Clients) Nw300r(ctx context.Context) (string, error) {
	if c.nw300r == nil {
		return "", domainerr.New(domainerr.Unavailable, "NW300R_GRPC_ADDR is not configured")
	}
	r, err := c.nw300r.Nw300R(ctx, &nw300r.Nw300RRequest{})
	if err != nil {
		return "", fmt.Errorf("nw300r: %w", err)
	}
	return r.GetStatus(), nil
}

// Nw500r calls NW500R's program rpc for the code table ptype (3 characters) and returns its status.
func (c *Clients) Nw500r(ctx context.Context, ptype string) (string, error) {
	if c.nw500r == nil {
		return "", domainerr.New(domainerr.Unavailable, "NW500R_GRPC_ADDR is not configured")
	}
	if len(ptype) > 3 {
		return "", domainerr.New(domainerr.InvalidArgument, "ptype must be at most 3 characters")
	}
	r, err := c.nw500r.Nw500R(ctx, &nw500r.Nw500RRequest{Ptype: ptype})
	if err != nil {
		return "", fmt.Errorf("nw500r: %w", err)
	}
	return r.GetStatus(), nil
}
