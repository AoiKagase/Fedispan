package relay

import (
	"context"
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
			metadata = federation.ServerMetadata{Registration: "unknown"}
		}
		if ctx.Err() != nil {
			cancel()
			return ctx.Err()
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
