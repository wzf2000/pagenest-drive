package fs

import "testing"

func TestEXTImportRelativePaths(t *testing.T) {
	for _, name := range []string{"", ".", "..", "/etc/passwd", "../a", "a/../b", "a/./b", "a//b", "a\\b", "a\x00b", "C:/private", "C:private"} {
		if err := ValidatePhysicalRelativePath(name); err == nil {
			t.Errorf("accepted unsafe path %q", name)
		}
	}
	for _, name := range []string{"hello.txt", "中文/图片.png", "foo/.hidden", "a/%2e%2e.txt", "a..b/file"} {
		if err := ValidatePhysicalRelativePath(name); err != nil {
			t.Errorf("rejected safe path %q: %v", name, err)
		}
	}
}
