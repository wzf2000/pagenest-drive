package entitysource

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

type resetRequestTestHandler struct {
	driver.Handler
	file *os.File
}

func (h resetRequestTestHandler) Open(context.Context, string) (*os.File, error) {
	return h.file, nil
}

func (h resetRequestTestHandler) Capabilities() *driver.Capabilities {
	features := &boolset.BooleanSet{}
	boolset.Sets(map[driver.HandlerCapability]bool{driver.HandlerCapabilityInboundGet: true}, features)
	return &driver.Capabilities{StaticFeatures: features}
}

type resetRequestTestEntity struct{ fs.Entity }

func (resetRequestTestEntity) Source() string { return "synthetic-source" }

func testLocalSource(file *os.File) *entitySource {
	return &entitySource{
		e:       resetRequestTestEntity{},
		handler: resetRequestTestHandler{file: file},
		pos:     2,
		o:       &EntitySourceOptions{Ctx: context.Background()},
	}
}

func TestResetRequestClosesInboundFileAfterSeekFailure(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()

	source := testLocalSource(reader)
	n, err := source.Read(make([]byte, 1))
	if n != 0 || err == nil || !strings.HasPrefix(err.Error(), "failed to seek inbound file: ") {
		t.Fatalf("Read after a failed inbound seek = %d, %v; wanted the seek error", n, err)
	}
	if _, err := reader.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("failed seek left the inbound file open (Stat error: %v)", err)
	}
	if source.rsc != nil {
		t.Fatal("failed seek installed an inbound reader")
	}
	if err := source.Close(); err != nil {
		t.Fatalf("Close after the failed seek: %v", err)
	}
}

func TestResetRequestKeepsSuccessfulInboundFileUntilClose(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "source-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("abcde"); err != nil {
		t.Fatal(err)
	}

	source := testLocalSource(file)
	got := make([]byte, 3)
	if _, err := io.ReadFull(source, got); err != nil || string(got) != "cde" {
		t.Fatalf("Read after successful seek = %q, %v; wanted cde", got, err)
	}
	if _, err := file.Stat(); err != nil {
		t.Fatalf("successful seek closed the file prematurely: %v", err)
	}
	if err := source.Close(); err != nil {
		t.Fatalf("Close after successful read: %v", err)
	}
	if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Close did not release the inbound file: %v", err)
	}
}
