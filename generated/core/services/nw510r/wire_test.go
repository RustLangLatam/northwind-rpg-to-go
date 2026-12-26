package nw510r_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	nw510r "milton_prism/core/services/nw510r"
	"milton_prism/core/services/nw510r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/screenstate"
)

func TestBuildRegistersBothServices(t *testing.T) {
	t.Setenv("GRPC_ALLOW_PLAINTEXT", "true")
	t.Setenv("GRPC_AUTH_MODE", "token")
	t.Setenv("AUTH_TOKEN_PUBLIC_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("AUTH_TOKEN_AUDIENCE", "nw510r")
	t.Setenv("GRPC_PORT", "0")
	t.Setenv("METRICS_PORT", "0")
	cfg, err := svcruntime.ConfigFromEnv("nw510r", os.Getenv)
	require.NoError(t, err)
	srv, err := svcruntime.NewServer(cfg)
	require.NoError(t, err)
	tables, err := repositories.NewTables("NWLIB")
	require.NoError(t, err)
	sc, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	repo, err := nw510r.Build(srv, &svcruntime.Holder[*db2access.Store]{}, tables, sc)
	require.NoError(t, err)
	require.NotNil(t, repo)
	info := srv.GRPC().GetServiceInfo()
	require.Contains(t, info, "milton_prism.services.nw510r.v1.Nw510rService")
	require.Contains(t, info, "milton_prism.services.nw510r.v1.Nw510rScreen")
	// the store never connected: readiness fails instead of answering a static 200
	require.Error(t, repo.Ping(context.Background()))
}
