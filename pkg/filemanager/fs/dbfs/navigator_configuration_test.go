package dbfs

import (
	"context"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
)

type navigatorConfigProvider struct {
	setting.Provider
	load func(context.Context) *setting.DBFS
}

func (p navigatorConfigProvider) DBFS(ctx context.Context) *setting.DBFS {
	return p.load(ctx)
}

func navigatorConfigFixture(t *testing.T, provider setting.Provider) *DBFS {
	t.Helper()
	hasher, err := hashid.New("navigator configuration regression")
	if err != nil {
		t.Fatal(err)
	}
	return NewDatabaseFS(&ent.User{ID: 42}, nil, nil, nil, nil, provider, nil, hasher, nil, nil, nil, nil).(*DBFS)
}

func navigatorTestURI(t *testing.T, raw string) *fs.URI {
	t.Helper()
	uri, err := fs.NewUriFromString(raw)
	if err != nil {
		t.Fatal(err)
	}
	return uri
}

func TestNavigatorConfigIsLoadedOnlyForNewNavigator(t *testing.T) {
	calls, maxPageSize := 0, 8
	provider := navigatorConfigProvider{load: func(context.Context) *setting.DBFS {
		calls++
		return &setting.DBFS{MaxPageSize: maxPageSize}
	}}
	database := navigatorConfigFixture(t, provider)
	ctx := context.Background()
	first, err := database.getNavigator(ctx, navigatorTestURI(t, "cloudreve://my/first"))
	if err != nil {
		t.Fatal(err)
	}
	maxPageSize = 15
	second, err := database.getNavigator(ctx, navigatorTestURI(t, "cloudreve://my/second"))
	if err != nil || second != first || calls != 1 || first.(*myNavigator).config.MaxPageSize != 8 {
		t.Fatalf("second lookup did not reuse the configured navigator: calls=%d err=%v", calls, err)
	}
	trash, err := database.getNavigator(ctx, navigatorTestURI(t, "cloudreve://trash"))
	if err != nil || calls != 2 || trash.(*trashNavigator).config.MaxPageSize != 15 {
		t.Fatalf("new navigator did not load current settings: calls=%d err=%v", calls, err)
	}
	fresh := navigatorConfigFixture(t, provider)
	another, err := fresh.getNavigator(ctx, navigatorTestURI(t, "cloudreve://my/first"))
	if err != nil || another == first || calls != 3 || another.(*myNavigator).config.MaxPageSize != 15 {
		t.Fatalf("new DBFS did not load current settings: calls=%d err=%v", calls, err)
	}
}

func TestNavigatorConfigMissDoesNotBlockCachedLookup(t *testing.T) {
	type blockKey struct{}
	loading := make(chan struct{})
	provider := navigatorConfigProvider{load: func(ctx context.Context) *setting.DBFS {
		if ctx.Value(blockKey{}) != nil {
			close(loading)
			<-ctx.Done()
		}
		return &setting.DBFS{MaxPageSize: 8}
	}}
	database := navigatorConfigFixture(t, provider)
	ctx := context.Background()
	home := navigatorTestURI(t, "cloudreve://my/first")
	trash := navigatorTestURI(t, "cloudreve://trash")
	if _, err := database.getNavigator(ctx, home); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithCancel(context.WithValue(ctx, blockKey{}, true))
	defer cancel()
	miss := make(chan error, 1)
	go func() {
		_, err := database.getNavigator(waitCtx, trash)
		miss <- err
	}()
	select {
	case <-loading:
	case <-time.After(2 * time.Second):
		t.Fatal("new navigator did not start loading settings")
	}
	hit := make(chan error, 1)
	go func() {
		_, err := database.getNavigator(ctx, home)
		hit <- err
	}()
	select {
	case err := <-hit:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cached lookup awaited unrelated settings I/O")
	}
	cancel()
	if err := <-miss; err != nil {
		t.Fatal(err)
	}
}
