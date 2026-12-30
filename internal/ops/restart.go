// Package ops holds service operations that cat9s and the tscatalog CLI share.
package ops

import (
	"context"
	"fmt"
	"io"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/syncer"
)

// Local restarts the local side of one service.
type Local interface {
	Restart(ctx context.Context, cat *catalog.File, name string, w io.Writer) error
}

// Publisher re-runs VIP Service, Serve, and advertise for catalog names.
// It never writes the ACL.
type Publisher interface {
	Republish(ctx context.Context, cat *catalog.File, names []string, w io.Writer) error
}

// RestartAndPublish restarts every name in order, then republishes the ones
// that restarted and are published. A failed restart is written to errw and
// does not stop the rest, and its service is not republished; a service whose
// restart failed must not be advertised on the strength of an old listener.
// Unpublished services are local-only and never reach the Publisher.
//
// It returns the names that restarted and the first error of any kind. A
// republish failure is written to errw like a restart failure.
func RestartAndPublish(ctx context.Context, cat *catalog.File, names []string, local Local, pub Publisher, out, errw io.Writer) ([]string, error) {
	var first error
	var restarted []string
	for _, name := range names {
		if err := local.Restart(ctx, cat, name, out); err != nil {
			fmt.Fprintln(errw, err)
			if first == nil {
				first = err
			}
			continue
		}
		restarted = append(restarted, name)
	}
	if len(restarted) == 0 {
		return nil, first
	}
	if publish := syncer.PublishedNames(cat, restarted); len(publish) > 0 {
		if err := pub.Republish(ctx, cat, publish, out); err != nil {
			fmt.Fprintln(errw, err)
			if first == nil {
				first = err
			}
		}
	}
	return restarted, first
}
