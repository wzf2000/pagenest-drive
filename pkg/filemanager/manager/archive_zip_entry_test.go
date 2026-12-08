package manager

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
	"time"
)

func TestArchiveZIPEntryName(t *testing.T) {
	for _, tc := range []struct {
		label  string
		parent string
		name   string
		want   string
	}{
		{"standalone", "/", "单独 说明.txt", "单独 说明.txt"},
		{"selected folder under another folder", "/课程资料 📁/甲 组", "notes.txt", "课程资料 📁/甲 组/notes.txt"},
		{"selected folder under user root", "课程资料 📁/乙 组 😀", "空白 文件.txt", "课程资料 📁/乙 组 😀/空白 文件.txt"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			header := archiveEntryHeader(tc.parent, tc.name, time.Time{}, 0, false)
			if header.Name != tc.want {
				t.Fatalf("name = %q, want %q", header.Name, tc.want)
			}
		})
	}
}

func TestArchiveZIPCentralDirectory(t *testing.T) {
	modified := time.Date(2026, 11, 22, 9, 30, 0, 0, time.UTC)
	entries := []struct {
		parent string
		name   string
		want   string
		body   string
	}{
		{"/课程资料 📁/甲 组", "notes.txt", "课程资料 📁/甲 组/notes.txt", "甲组内容\n"},
		{"/课程资料 📁/乙 组 😀", "notes.txt", "课程资料 📁/乙 组 😀/notes.txt", "乙组的不同内容\n"},
		{"/课程资料 📁/乙 组 😀", "空白 文件.txt", "课程资料 📁/乙 组 😀/空白 文件.txt", ""},
		{"/", "单独 说明.txt", "单独 说明.txt", "独立文件\n"},
	}
	for _, mode := range []struct {
		label       string
		compression bool
		method      uint16
	}{
		{"stored streaming archive", false, zip.Store},
		{"compressed archive", true, zip.Deflate},
	} {
		t.Run(mode.label, func(t *testing.T) {
			var data bytes.Buffer
			writer := zip.NewWriter(&data)
			for _, entry := range entries {
				header := archiveEntryHeader(entry.parent, entry.name, modified, uint64(len(entry.body)), mode.compression)
				out, err := writer.CreateHeader(header)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = io.WriteString(out, entry.body); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			archive, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if len(archive.File) != len(entries) {
				t.Fatalf("entry count = %d, want %d", len(archive.File), len(entries))
			}
			for i, want := range entries {
				got := archive.File[i]
				if got.Name != want.want || got.Method != mode.method || got.NonUTF8 ||
					got.UncompressedSize64 != uint64(len(want.body)) || !got.Modified.Equal(modified) {
					t.Fatalf("entry %d: name=%q method=%d nonUTF8=%v size=%d modified=%v", i, got.Name, got.Method, got.NonUTF8, got.UncompressedSize64, got.Modified)
				}
				in, err := got.Open()
				if err != nil {
					t.Fatal(err)
				}
				body, readErr := io.ReadAll(in)
				closeErr := in.Close()
				if readErr != nil || closeErr != nil || string(body) != want.body {
					t.Fatalf("entry %q: bytes=%q readErr=%v closeErr=%v", got.Name, body, readErr, closeErr)
				}
			}
		})
	}
}
