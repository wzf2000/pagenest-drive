//go:build linux && go1.24

package entitysource

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

const testGuardedMediaPayload = "0123456789abcdefghijklmnop"

type mediaTestSource struct {
	EntitySource
	name, exposed string
	bytes         int64
	local         bool
	opens         int
	fd            *os.File
}

func (s *mediaTestSource) Entity() fs.Entity                { return fs.NewEntity(&ent.Entity{Size: s.bytes}) }
func (s *mediaTestSource) IsLocal() bool                    { return s.local }
func (s *mediaTestSource) LocalPath(context.Context) string { return s.exposed }
func (s *mediaTestSource) OpenGuardedMediaInput(context.Context) (*os.File, error) {
	s.opens++
	f, err := os.Open(s.name)
	s.fd = f
	return f, err
}

func mediaFixture(t *testing.T) *mediaTestSource {
	t.Helper()
	name := filepath.Join(t.TempDir(), "original.bin")
	if err := os.WriteFile(name, []byte(testGuardedMediaPayload), 0600); err != nil {
		t.Fatal(err)
	}
	return &mediaTestSource{name: name, bytes: int64(len(testGuardedMediaPayload)), local: true}
}

func TestGuardedMediaDescriptorInheritedSeekAfterUnlink(t *testing.T) {
	s := mediaFixture(t)
	fd, err := OpenGuardedMediaDescriptor(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()
	if err := os.Remove(s.name); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGuardedMediaDescriptorChild$")
	cmd.Env = append(os.Environ(), "EXT_MEDIA_FD_CHILD_TEST=1")
	cmd.ExtraFiles = []*os.File{fd}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child seek: %v, %s", err, output)
	}
	if s.opens != 1 {
		t.Fatalf("opened %d input descriptors", s.opens)
	}
}

func TestGuardedMediaDescriptorChild(t *testing.T) {
	if os.Getenv("EXT_MEDIA_FD_CHILD_TEST") != "1" {
		return
	}
	f, err := os.Open(GuardedMediaDescriptorPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, pos := range []int64{17, 2, 11} {
		if n, err := f.Seek(pos, io.SeekStart); err != nil || n != pos {
			t.Fatalf("seek: %d %v", n, err)
		}
		var bytes [4]byte
		if n, err := io.ReadFull(f, bytes[:]); err != nil || n != 4 || string(bytes[:]) != testGuardedMediaPayload[pos:pos+4] {
			t.Fatalf("exact seek read: %d %q %v", n, bytes, err)
		}
	}
}

func TestGuardedDescriptorNeverSubstitutesForLocalPathOrRemote(t *testing.T) {
	s := mediaFixture(t)
	for _, v := range []struct {
		local bool
		path  string
	}{{true, s.name}, {false, ""}, {false, s.name}} {
		s.local, s.exposed = v.local, v.path
		if f, err := OpenGuardedMediaDescriptor(context.Background(), s); f != nil || !errors.Is(err, ErrGuardedMediaInput) {
			t.Fatalf("non-pathless input reached descriptor: %v %v", f, err)
		}
	}
	if s.opens != 0 {
		t.Fatal("unexpected descriptor open")
	}
	s.local, s.exposed, s.bytes = true, "", s.bytes+1
	if f, err := OpenGuardedMediaDescriptor(context.Background(), s); f != nil || !errors.Is(err, ErrGuardedMediaInput) {
		t.Fatalf("mismatching size admitted: %v %v", f, err)
	}
	if _, err := s.fd.Stat(); err == nil {
		t.Fatal("rejected descriptor not closed")
	}
}

func TestStageGuardedMediaInputUsesExactPrivateExtentAndCleanup(t *testing.T) {
	s := mediaFixture(t)
	base := filepath.Join(t.TempDir(), "temp")
	staged, cleanup, err := StageGuardedMediaInput(context.Background(), s, base, "docx", s.bytes)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if filepath.Dir(filepath.Dir(staged)) != base || filepath.Base(staged) != "input.docx" {
		t.Fatalf("unexpected staged path: %s", staged)
	}
	directory, err := os.Stat(filepath.Dir(staged))
	if err != nil || directory.Mode().Perm() != 0700 {
		t.Fatalf("not a private staging directory: %v", err)
	}
	file, err := os.Lstat(staged)
	if err != nil || file.Mode().Perm() != 0600 || file.Size() != s.bytes {
		t.Fatalf("not a private exact input: %v", err)
	}
	if got, err := os.ReadFile(staged); err != nil || string(got) != testGuardedMediaPayload {
		t.Fatalf("staged bytes: %q %v", got, err)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err != nil {
		t.Fatalf("repeat cleanup: %v", err)
	}
	if _, err := os.Lstat(filepath.Dir(staged)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch left on disk: %v", err)
	}
	if got, err := os.ReadFile(s.name); err != nil || string(got) != testGuardedMediaPayload {
		t.Fatalf("source changed: %q %v", got, err)
	}
}

func TestStageGuardedMediaRejectsLimitsAndUntrustedTempRoots(t *testing.T) {
	s := mediaFixture(t)
	parent := t.TempDir()
	for _, row := range []struct {
		ext   string
		limit int64
	}{{"docx", s.bytes - 1}, {"../docx", s.bytes}, {"docx?x", s.bytes}} {
		if path, release, err := StageGuardedMediaInput(context.Background(), s, parent, row.ext, row.limit); path != "" || release != nil || !errors.Is(err, ErrGuardedMediaInput) {
			t.Fatalf("unsafe temp request admitted: %q %v", path, err)
		}
	}
	if s.opens != 0 {
		t.Fatal("invalid limit or extension opened input")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f, err := OpenGuardedMediaDescriptor(ctx, s); f != nil || !errors.Is(err, ErrGuardedMediaInput) || s.opens != 0 {
		t.Fatalf("canceled input opened: %v, %v", f, err)
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{alias, filepath.Join(alias, "child"), filepath.Join(parent, reloadobject.Namespace)} {
		if path, release, err := StageGuardedMediaInput(context.Background(), s, base, "docx", s.bytes); path != "" || release != nil || !errors.Is(err, ErrGuardedMediaInput) {
			t.Fatalf("untrusted or reserved temp root admitted: %q %v", path, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(parent, reloadobject.Namespace)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reserved temp dir created: %v", err)
	}
}
