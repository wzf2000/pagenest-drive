package manager

import (
	"context"
	"fmt"
	"io"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/search"
)

type recycledEntityReader struct {
	io.ReadCloser
	recycle func()
}

func (r *recycledEntityReader) Close() error {
	err := r.ReadCloser.Close()
	if r.recycle != nil {
		r.recycle()
		r.recycle = nil
	}
	return err
}

func init() {
	search.RegisterDefaultContentOpenerFactory(func(depAny any) search.ContentOpener {
		dep, ok := depAny.(dependency.Dep)
		if !ok || dep == nil {
			return nil
		}
		return func(ctx context.Context, owner *ent.User, f *ent.File) (io.ReadCloser, error) {
			if f == nil || f.PrimaryEntity <= 0 || owner == nil {
				return nil, fmt.Errorf("file has no primary entity")
			}
			m := NewFileManager(dep, owner)
			src, err := m.GetEntitySource(ctx, f.PrimaryEntity)
			if err != nil {
				m.Recycle()
				return nil, err
			}
			return &recycledEntityReader{
				ReadCloser: src,
				recycle:    m.Recycle,
			}, nil
		}
	})
}
