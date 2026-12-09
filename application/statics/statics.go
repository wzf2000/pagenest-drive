package statics

import (
	"bufio"
	"debug/buildinfo"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/gin-contrib/static"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const StaticFolder = "statics"

//go:embed assets.zip
var zipContent string

type GinFS struct {
	FS       http.FileSystem
	metadata fs.FS
}

type version struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Open 打开文件
func (b *GinFS) Open(name string) (http.File, error) {
	return b.FS.Open(name)
}

// Exists 文件是否存在
func (b *GinFS) Exists(prefix string, filepath string) bool {
	if b.metadata != nil {
		name := strings.TrimPrefix(filepath, "/")
		if name == "" {
			name = "."
		}
		_, err := fs.Stat(b.metadata, name)
		return err == nil
	}
	f, err := b.FS.Open(filepath)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// NewServerStaticFS 初始化静态资源文件
func NewServerStaticFS(l logging.Logger, statics fs.FS, isPro bool) (static.ServeFileSystem, error) {
	return NewServerStaticFSLazy(l, func() fs.FS { return statics }, isPro)
}

// NewServerStaticFSLazy does not initialize embedded resources when a local
// static directory is configured. The supplier is called only for the ZIP path.
func NewServerStaticFSLazy(l logging.Logger, statics func() fs.FS, isPro bool) (static.ServeFileSystem, error) {
	return newServerStaticFSAt(l, statics, isPro, util.DataPath(StaticFolder))
}

func newServerStaticFSAt(l logging.Logger, statics func() fs.FS, isPro bool, directory string) (static.ServeFileSystem, error) {
	var staticFS static.ServeFileSystem
	if util.Exists(directory) {
		l.Info("Folder with %q already exists, it will be used to serve static files.", directory)
		staticFS = static.LocalFile(directory, false)
	} else {
		// 初始化静态资源
		embedFS, err := fs.Sub(statics(), "assets/build")
		if err != nil {
			return nil, fmt.Errorf("failed to initialize static resources: %w", err)
		}

		staticFS = &GinFS{
			FS:       http.FS(embedFS),
			metadata: embedFS,
		}
	}
	// 检查静态资源的版本
	f, err := staticFS.Open("version.json")
	if err != nil {
		l.Warning("Missing version identifier file in static resources, please delete \"statics\" folder and rebuild it.")
		return staticFS, nil
	}
	defer f.Close()

	b, err := io.ReadAll(f)
	if err != nil {
		l.Warning("Failed to read version identifier file in static resources, please delete \"statics\" folder and rebuild it.")
		return staticFS, nil
	}

	var v version
	if err := json.Unmarshal(b, &v); err != nil {
		l.Warning("Failed to parse version identifier file in static resources: %s", err)
		return staticFS, nil
	}

	staticName := "pagenest-drive-frontend"
	if isPro {
		staticName += "-pro"
	}

	if v.Name != staticName {
		l.Error("Static resource version mismatch, please delete \"statics\" folder and rebuild it.")
	}

	if v.Version != constants.BackendVersion {
		l.Error("Static resource version mismatch [Current %s, Desired: %s]，please delete \"statics\" folder and rebuild it.", v.Version, constants.BackendVersion)
	}

	return staticFS, nil
}

func NewStaticFS(l logging.Logger) fs.FS {
	embedFS, err := newZIPFS(zipContent, getBuildTime(), staticCacheBytes, staticCacheEntryBytes)
	if err != nil {
		l.Panic("Static resource is not a valid zip file: %s", err)
	}
	return embedFS
}

// Eject 抽离内置静态资源
func Eject(l logging.Logger, statics fs.FS) error {
	return ejectTo(l, statics, util.DataPath(StaticFolder))
}

func ejectTo(l logging.Logger, statics fs.FS, directory string) error {
	// 初始化静态资源
	embedFS, err := fs.Sub(statics, "assets/build")
	if err != nil {
		l.Panic("Failed to initialize static resources: %s", err)
	}

	var walk func(relPath string, d fs.DirEntry, err error) error
	walk = func(relPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("failed to read info of %q: %s, skipping...", relPath, err)
		}

		if !d.IsDir() {
			// 写入文件
			if !fs.ValidPath(relPath) {
				return fmt.Errorf("invalid static resource path")
			}
			dst := filepath.Join(directory, filepath.FromSlash(relPath))
			if err := ejectFile(embedFS, relPath, dst); err != nil {
				return err
			}
			l.Info("Ejecting %q...", dst)
		}
		return nil
	}

	// util.Log().Info("开始导出内置静态资源...")
	err = fs.WalkDir(embedFS, ".", walk)
	if err != nil {
		return fmt.Errorf("failed to eject static resources: %w", err)
	}

	l.Info("Finish ejecting static resources.")
	return nil
}

func ejectFile(statics fs.FS, name, destination string) (result error) {
	source, err := statics.Open(name)
	if err != nil {
		return err
	}
	defer func() {
		if err := source.Close(); result == nil {
			result = err
		}
	}()
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if err := out.Close(); result == nil {
			result = err
		}
	}()
	_, result = io.Copy(out, bufio.NewReader(source))
	return result
}

func getBuildTime() (buildTime time.Time) {
	buildTime = time.Now()
	exe, err := os.Executable()
	if err != nil {
		return
	}
	info, err := buildinfo.ReadFile(exe)
	if err != nil {
		return
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.time" && s.Value != "" {
			if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
				buildTime = t
			}
			break
		}
	}
	return
}
