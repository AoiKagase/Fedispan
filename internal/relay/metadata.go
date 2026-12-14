package relay

import (
	"context"
	"log/slog"
	"time"

	"example.com/fedispan/internal/federation"
)

// Metadata is optional presentation data, not admission or delivery authority.
// Refresh at most four origins per cycle using the same protected client.
func (a *App) RefreshMetadata(ctx context.Context) error {
	members, err := a.Store.MetadataCandidates(ctx, time.Now(), 4)
	if err != nil {
		return err
	}
	for _, m := range members {
		permitted, err := a.Store.HostPermitted(ctx, a.Allowed, m.Host)
		if err != nil {
			return err
		}
		if !permitted {
			continue
		}
		request, cancel := context.WithTimeout(ctx, 25*time.Second)
		metadata, err := federation.FetchServerMetadata(request, a.HTTP, m.Actor)
		if err != nil {
			metadata = federation.ServerMetadata{Registration: "unknown", IconFailure: "metadata_unavailable"}
		}
		if ctx.Err() != nil {
			cancel()
			return ctx.Err()
		}
		if len(metadata.Icon) == 0 {
			if request.Err() != nil {
				metadata.IconFailure = "timeout"
			}
			slog.Info("server icon unavailable", "reason", metadata.IconFailure)
		}
		cancel()
		persist, done := context.WithTimeout(ctx, 3*time.Second)
		err = a.Store.SaveMetadata(persist, m, metadata)
		done()
		if err != nil {
			return err
		}
	}
	return nil
}
