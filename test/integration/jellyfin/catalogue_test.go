//go:build integration

package jellyfinit

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
)

// harnessCatalogue keeps what a sync of the harness server hands it.
type harnessCatalogue struct {
	catalogue.Store
	libraries []catalogue.Library
	items     map[string]jellyfin.Item
	files     int
	completed int
}

func (h *harnessCatalogue) Libraries(context.Context, int64) ([]catalogue.Library, error) {
	return h.libraries, nil
}

func (h *harnessCatalogue) Save(_ context.Context, page catalogue.Page) error {
	for _, item := range page.Items {
		h.items[item.ID] = item
		h.files += len(item.MediaSources)
	}
	return nil
}

func (h *harnessCatalogue) Completed(context.Context, int64, time.Time, bool) error {
	h.completed++
	return nil
}

func (h *harnessCatalogue) Link(context.Context, int64) error { return nil }

func (h *harnessCatalogue) Relink(context.Context, int64) error { return nil }

type harnessServer struct{ catalogue.Servers }

func (harnessServer) List(context.Context) ([]servers.Server, error) {
	return []servers.Server{{ID: 1, UpstreamID: 1}}, nil
}

// Reading library by library must find all that a query of everything finds.
func TestIntegration_CatalogueSyncReadsEveryLibrary(t *testing.T) {
	c := client(t)
	ctx := within(t, 2*time.Minute)
	libraries, err := c.Libraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store := &harnessCatalogue{items: map[string]jellyfin.Item{}}
	for i, l := range libraries {
		store.libraries = append(store.libraries, catalogue.Library{ID: int64(i + 1), ItemID: l.ItemID})
	}
	sync := catalogue.New(store, harnessServer{}, shared.manager(t, shared.apiKey), nil)

	if err := sync.Run(ctx, nil); err != nil {
		t.Fatal(err)
	}

	all, err := c.Items(ctx, jellyfin.ItemsQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, item := range all {
		if _, found := store.items[item.ID]; !found && item.ExtraType == "" {
			missing = append(missing, item.Type+" "+item.Name)
		}
	}
	slices.Sort(missing)
	if len(missing) != 0 || store.completed != len(libraries) || store.files == 0 {
		t.Errorf("missing %v; %d of %d libraries, %d items, %d files", missing, store.completed, len(libraries),
			len(store.items), store.files)
	}
}
