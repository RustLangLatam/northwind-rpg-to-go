// Package nw600r is the order entry program NW600R (Order Entry, display file NW600D) on the
// platform runtime. wire.go is its one composition point.
package nw600r

import (
	"context"
	_ "embed"
	"time"

	"google.golang.org/grpc"

	"milton_prism/core/services/nw600r/application"
	grpchandlers "milton_prism/core/services/nw600r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw600r/infrastructure/printer"
	"milton_prism/core/services/nw600r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw600r/v1"
	"milton_prism/pkg/screenstate"
)

// Descriptor is the screen descriptor the platform derived from the DDS, served unchanged
// by DescribeScreen.
//
//go:embed screens/nw600r.descriptor.json
var Descriptor []byte

// PORT-NOTE: [Customer, employee and shipper data are read from the shared tables] The
// programs NW100R, NW200R and NW500R own CUSMST, EMPMST and CODTBL but expose no lookup rpc,
// and NW600R reads those files directly (CHAIN CUSMSTR, EMPMSTR, CODTBLR), so the port reads
// the same existing tables through db2access and makes no call to those services. The prompt
// programs NW190R and NW490R are opened by the client through the call field, never from here.
//
// Deps are what the composition needs from the bootstrap.
type Deps struct {
	Store       repositories.StoreHolder
	Tables      repositories.Tables
	CommitMode  db2access.CommitMode
	Libraries   repositories.Libraries
	PrintDir    string // PRINT_OUTPUT_DIR; empty: no invoice file is written
	Clock       svcruntime.Clock
	ScreenState screenstate.Config
}

// Register builds repository, printer, application and handlers and registers both
// services on the gRPC server.
func Register(server *grpc.Server, d Deps) error {
	repo := repositories.New(d.Store, d.Tables, d.CommitMode, d.Libraries)
	svc, err := application.New(application.Config{
		Repo:       repo,
		Printer:    printer.New(repo, d.PrintDir),
		Now:        d.Clock.Now,
		User:       caller,
		Descriptor: Descriptor,
	})
	if err != nil {
		return err
	}
	pb.RegisterNw600RServiceServer(server, grpchandlers.NewProgramHandler(svc))
	pb.RegisterNw600RScreenServer(server, grpchandlers.NewScreenHandler(svc, d.ScreenState, Descriptor))
	return nil
}

// caller is @USER: the authenticated caller's name.
//
// PORT-GAP: [The job's user profile is replaced by the authenticated caller] @USER of the
// program status data structure is the user profile the job runs under; a stateless service
// has no job, so OHENTU holds the first 10 characters of the caller's token subject or
// certificate name (blank when the runtime gave none).
func caller(ctx context.Context) string {
	if c, ok := svcruntime.CallerFromContext(ctx); ok {
		return c.Subject
	}
	return ""
}

// ReadyCheck is the readiness of the datastore: the connection is up and answers a
// one-row read.
func ReadyCheck(holder *svcruntime.Holder[*db2access.Store], t repositories.Tables) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := holder.Ready(ctx); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return holder.Do(func(s *db2access.Store) error {
			_, err := s.Query(ctx, db2access.Select{Table: t.Codtbl, Columns: []string{"CTTYPE"}, Limit: 1})
			return err
		})
	}
}
