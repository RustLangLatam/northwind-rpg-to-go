package nw300r

import (
	"context"
	"os"
	"testing"

	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	"milton_prism/pkg/screenstate"
)

func TestBuild_RegistersBothServicesAndTheReadinessCheck(t *testing.T) {
	env := map[string]string{
		"GRPC_ALLOW_PLAINTEXT":          "true",
		"GRPC_AUTH_MODE":                "token",
		"AUTH_TOKEN_PUBLIC_KEY":         "0000000000000000000000000000000000000000000000000000000000000000",
		"AUTH_TOKEN_AUDIENCE":           "nw300r",
		"GRPC_HOST":                     "127.0.0.1",
		"METRICS_HOST":                  "127.0.0.1",
		"OTEL_EXPORTER_OTLP_ENDPOINT":   "",
		"OTEL_EXPORTER_OTLP_INSECURE":   "true",
		"GRPC_PORT":                     "0",
		"METRICS_PORT":                  "0",
		"GRPC_MTLS_ALLOWED_CLIENTS":     "",
		"AUTH_TOKEN_ALLOW_ANY_AUDIENCE": "",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := svcruntime.ConfigFromEnv("nw300r", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var key [32]byte
	for i := range key {
		key[i] = byte(i + 7)
	}
	ss, err := screenstate.New(key[:])
	if err != nil {
		t.Fatal(err)
	}
	holder := &svcruntime.Holder[*db2access.Store]{}
	if err := Build(srv, holder, db2access.Config{Library: "NWLIB", CommitMode: db2access.CommitCS}, ss); err != nil {
		t.Fatal(err)
	}
	info := srv.GRPC().GetServiceInfo()
	for _, name := range []string{pb.Nw300RService_ServiceDesc.ServiceName, pb.Nw300RScreen_ServiceDesc.ServiceName} {
		if _, ok := info[name]; !ok {
			t.Fatalf("%s is not registered", name)
		}
	}
	if len(info[pb.Nw300RScreen_ServiceDesc.ServiceName].Methods) != 6 {
		t.Fatalf("screen methods %v", info[pb.Nw300RScreen_ServiceDesc.ServiceName].Methods)
	}
	if err := holder.Ready(context.Background()); err == nil {
		t.Fatal("a store that never connected is ready")
	}
}
