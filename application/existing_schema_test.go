package application

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

type adoptionConfig struct{ conf.ConfigProvider }

func (adoptionConfig) System() *conf.System {
	return &conf.System{Mode: conf.MasterMode, Debug: true}
}

func (adoptionConfig) Database() *conf.Database {
	return &conf.Database{RequireExistingSchema: true}
}

func (adoptionConfig) Redis() *conf.Redis {
	return &conf.Redis{}
}

type checkpointBootstrapConfig struct{ adoptionConfig }

func (checkpointBootstrapConfig) Database() *conf.Database {
	return &conf.Database{}
}

func (checkpointBootstrapConfig) Redis() *conf.Redis {
	return &conf.Redis{Server: "synthetic", GracefulLockCheckpointID: "synthetic"}
}

func TestRedisLockCheckpointRejectsBootstrapBeforeDependencies(t *testing.T) {
	var calls []string
	s := server{dep: adoptionPrepareDep{calls: &calls}, config: checkpointBootstrapConfig{}}
	err := s.prepare()
	if err == nil || !strings.Contains(err.Error(), "Database.RequireExistingSchema") || len(calls) != 0 {
		t.Fatalf("checkpoint bootstrap must fail before any dependency: calls=%v err=%v", calls, err)
	}
}

type adoptionPrepareDep struct {
	dependency.Dep
	calls *[]string
	dbErr error
}

func (d adoptionPrepareDep) DBClient() *ent.Client {
	*d.calls = append(*d.calls, "preflight")
	if d.dbErr != nil {
		panic(d.dbErr)
	}
	return &ent.Client{}
}

func (d adoptionPrepareDep) KV() cache.Driver {
	*d.calls = append(*d.calls, "get-cache")
	return failingAdoptionCache{calls: d.calls}
}

var errAdoptionCache = errors.New("synthetic cache failure")

type failingAdoptionCache struct {
	cache.Driver
	calls *[]string
}

func (c failingAdoptionCache) Delete(prefix string, keys ...string) error {
	*c.calls = append(*c.calls, "invalidate:"+prefix)
	return errAdoptionCache
}

func TestPrepareExistingDatabaseGateRunsBeforeCache(t *testing.T) {
	t.Setenv("EXT_DEV_DIAGNOSTICS", "")
	t.Run("rejected database never touches cache", func(t *testing.T) {
		var calls []string
		dbErr := errors.New("synthetic database refusal")
		s := server{dep: adoptionPrepareDep{calls: &calls, dbErr: dbErr}, config: adoptionConfig{}}
		func() {
			defer func() {
				if recovered := recover(); recovered != dbErr {
					t.Fatalf("expected preflight refusal; got %v", recovered)
				}
			}()
			_ = s.prepare()
		}()
		if !reflect.DeepEqual(calls, []string{"preflight"}) || s.kv != nil {
			t.Fatalf("cache was touched after rejected preflight: %v", calls)
		}
	})
	t.Run("existing database cannot start with unverified cached settings", func(t *testing.T) {
		var calls []string
		s := server{dep: adoptionPrepareDep{calls: &calls}, config: adoptionConfig{}}
		err := s.prepare()
		if !errors.Is(err, errAdoptionCache) || !strings.Contains(err.Error(), "invalidate cached settings") {
			t.Fatalf("expected an explicit stale settings refusal; got %v", err)
		}
		if want := []string{"preflight", "get-cache", "invalidate:" + setting.KvSettingPrefix}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("unexpected startup order: %v", calls)
		}
		if s.server != nil {
			t.Fatal("prepared public routing after cache failure")
		}
	})
}
