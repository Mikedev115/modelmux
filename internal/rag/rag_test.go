package rag

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestChunkTextEmpty(t *testing.T) {
	for _, in := range []string{"", "   ", "\r\n\r\n", "\t\n "} {
		if got := ChunkText(in, 100, 10); len(got) != 0 {
			t.Fatalf("ChunkText(%q) = %q, want none", in, got)
		}
	}
}

func TestChunkTextShortIsOneExactChunk(t *testing.T) {
	in := "hello world"
	got := ChunkText(in, 100, 10)
	if len(got) != 1 || got[0] != in {
		t.Fatalf("ChunkText = %q, want [%q]", got, in)
	}
}

func TestChunkTextNormalizesCRLF(t *testing.T) {
	in := "a\r\n\r\nb"
	got := ChunkText(in, 100, 0)
	if len(got) != 1 || got[0] != "a\n\nb" {
		t.Fatalf("ChunkText = %q, want [a\\n\\nb]", got)
	}
}

func TestChunkTextThaiLongNoSpacesSplitsOnRunes(t *testing.T) {
	in := strings.Repeat("ก", 25)
	const chunkChars = 10
	const overlap = 2
	got := ChunkText(in, chunkChars, overlap)
	if len(got) != 3 {
		t.Fatalf("chunks = %d (%q), want 3", len(got), got)
	}
	for i, c := range got {
		if !utf8.ValidString(c) {
			t.Fatalf("chunk %d is not valid UTF-8", i)
		}
		if n := len([]rune(c)); n > chunkChars {
			t.Fatalf("chunk %d has %d runes, limit %d", i, n, chunkChars)
		}
	}
	// Chunks must be exact windows of the source, each starting overlap runes
	// before the previous chunk ended.
	runes := []rune(in)
	start := 0
	for i, c := range got {
		end := start + len([]rune(c))
		if got := string(runes[start:end]); got != c {
			t.Fatalf("chunk %d = %q, want slice %q", i, c, got)
		}
		if i > 0 {
			prev := []rune(got[i-1])
			tail := string(prev[len(prev)-overlap:])
			head := string([]rune(c)[:overlap])
			if tail != head {
				t.Fatalf("overlap between %d and %d: prev tail %q, next head %q", i-1, i, tail, head)
			}
		}
		if end == len(runes) {
			if i != len(got)-1 {
				t.Fatalf("reached the end at chunk %d of %d", i, len(got))
			}
		} else {
			start = end - overlap
		}
	}
	if got[len(got)-1] != string(runes[len(runes)-len([]rune(got[len(got)-1])):]) {
		t.Fatalf("last chunk %q does not end at the source end", got[len(got)-1])
	}
}

func TestChunkTextParagraphsKeepOverlapContinuity(t *testing.T) {
	p1 := "alpha " + strings.Repeat("A", 74)
	p2 := "beta " + strings.Repeat("B", 75)
	p3 := "gamma " + strings.Repeat("C", 74)
	in := p1 + "\n\n" + p2 + "\n\n" + p3
	const chunkChars = 128
	const overlap = 10
	got := ChunkText(in, chunkChars, overlap)
	if len(got) < 3 {
		t.Fatalf("chunks = %d (%q), want at least 3", len(got), got)
	}
	if strings.ContainsAny(strings.Join(got, ""), "\r") {
		t.Fatalf("normalized text still holds a CR")
	}
	runes := []rune(in)
	start := 0
	for i, c := range got {
		if strings.TrimSpace(c) == "" {
			t.Fatalf("chunk %d is empty", i)
		}
		if n := len([]rune(c)); n > chunkChars {
			t.Fatalf("chunk %d has %d runes, limit %d", i, n, chunkChars)
		}
		end := start + len([]rune(c))
		if end > len(runes) || string(runes[start:end]) != c {
			t.Fatalf("chunk %d = %q is not the slice [%d:%d]", i, c, start, end)
		}
		if i > 0 {
			prev := []rune(got[i-1])
			if len(prev) < overlap {
				t.Fatalf("previous chunk shorter than overlap")
			}
			if string(prev[len(prev)-overlap:]) != string([]rune(c)[:overlap]) {
				t.Fatalf("chunk %d does not start with the previous %d runes", i, overlap)
			}
		}
		if end == len(runes) {
			if i != len(got)-1 {
				t.Fatalf("reached end before last chunk")
			}
			continue
		}
		prevEnd := end
		start = prevEnd - overlap
	}
	last := got[len(got)-1]
	if !strings.HasSuffix(in, last) {
		t.Fatalf("last chunk %q is not the suffix of the source", last)
	}
}

func TestStoreCreateAppendSearchAndDelete(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "stores"))
	if err != nil {
		t.Fatal(err)
	}
	if got := st.List(); len(got) != 0 {
		t.Fatalf("fresh store list = %+v, want empty", got)
	}

	meta, err := st.Create("handbook", "bge-m3")
	if err != nil {
		t.Fatal(err)
	}
	if !ValidStoreID(meta.ID) || len(meta.ID) != len("vs_")+12 {
		t.Fatalf("store id = %q", meta.ID)
	}
	if meta.Name != "handbook" || meta.EmbeddingModel != "bge-m3" || meta.Chunks != 0 || meta.Bytes != 0 || len(meta.Files) != 0 {
		t.Fatalf("created meta = %+v", meta)
	}
	if !st.Has(meta.ID) {
		t.Fatalf("Has(%q) = false after Create", meta.ID)
	}
	if list := st.List(); len(list) != 1 || list[0].ID != meta.ID {
		t.Fatalf("List = %+v", list)
	}

	fm, err := st.Append(meta.ID, "a.md", []Chunk{
		{Text: "alpha one", Vector: []float32{1, 0, 0}},
		{Text: "alpha two", Vector: []float32{0.9, 0.1, 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fm.ID) != len("file_")+12 || !strings.HasPrefix(fm.ID, "file_") {
		t.Fatalf("file id = %q", fm.ID)
	}
	if fm.Filename != "a.md" || fm.Chunks != 2 || fm.Bytes != int64(len("alpha one")+len("alpha two")) {
		t.Fatalf("file meta = %+v", fm)
	}

	gotMeta, chunks, err := st.Get(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotMeta.Chunks != 2 || gotMeta.Bytes != fm.Bytes || len(gotMeta.Files) != 1 || len(chunks) != 2 {
		t.Fatalf("meta = %+v, chunks = %d", gotMeta, len(chunks))
	}
	for i, c := range chunks {
		if c.FileID != fm.ID || c.Seq != i || c.ID == "" {
			t.Fatalf("chunk %d = %+v", i, c)
		}
	}

	// A second file with an orthogonal vector so the ordering is unambiguous.
	fm2, err := st.Append(meta.ID, "b.md", []Chunk{
		{Text: "beta one", Vector: []float32{0, 1, 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if fm2.Filename != "b.md" || fm2.Chunks != 1 {
		t.Fatalf("second file = %+v", fm2)
	}

	matches, err := st.Search(meta.ID, []float64{1, 0, 0}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 {
		t.Fatalf("matches = %+v, want 2", matches)
	}
	if matches[0].Text != "alpha one" || matches[0].Filename != "a.md" || math.Abs(matches[0].Score-1) > 1e-6 {
		t.Fatalf("top match = %+v", matches[0])
	}
	if matches[1].Text != "alpha two" {
		t.Fatalf("second match = %+v", matches[1])
	}
	if matches[1].Score >= matches[0].Score {
		t.Fatalf("scores not descending: %+v", matches)
	}

	// topK <= 0 means the default of 10.
	all, err := st.Search(meta.ID, []float64{1, 0, 0}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("default topK returned %d matches, want 3", len(all))
	}

	// A differently sized vector is refused rather than scored against a
	// truncated loop.
	if _, err := st.Search(meta.ID, []float64{1, 0}, 0); err == nil {
		t.Fatal("Search with wrong query dimension succeeded")
	}

	if err := st.Delete(meta.ID); err != nil {
		t.Fatal(err)
	}
	if st.Has(meta.ID) {
		t.Fatal("Has is true after Delete")
	}
	if _, _, err := st.Get(meta.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete err = %v, want ErrNotFound", err)
	}
	if err := st.Delete(meta.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete err = %v, want ErrNotFound", err)
	}
	if list := st.List(); len(list) != 0 {
		t.Fatalf("List after Delete = %+v", list)
	}
}

func TestStoreAppendDimensionMismatch(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	meta, err := st.Create("dim", "bge")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(meta.ID, "a.md", []Chunk{{Text: "a", Vector: []float32{1, 0, 0}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Append(meta.ID, "b.md", []Chunk{{Text: "b", Vector: []float32{1, 0}}}); err == nil {
		t.Fatal("Append with a different vector dimension succeeded")
	}
	// The failed append must leave the store untouched.
	gotMeta, chunks, err := st.Get(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotMeta.Chunks != 1 || len(gotMeta.Files) != 1 || len(chunks) != 1 {
		t.Fatalf("store changed after failed append: meta=%+v chunks=%d", gotMeta, len(chunks))
	}
	// A different size within one Append call is refused too.
	if _, err := st.Append(meta.ID, "c.md", []Chunk{
		{Text: "c1", Vector: []float32{1, 0, 0}},
		{Text: "c2", Vector: []float32{1, 0}},
	}); err == nil {
		t.Fatal("Append with mixed dimensions succeeded")
	}
}

func TestStorePersistsAcrossOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rag")
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := st.Create("persisted", "bge")
	if err != nil {
		t.Fatal(err)
	}
	fm, err := st.Append(meta.ID, "doc.md", []Chunk{
		{Text: "first", Vector: []float32{0.5, 0.5, 0}},
		{Text: "second", Vector: []float32{0, 0.5, 0.5}},
	})
	if err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.List()
	if len(list) != 1 || list[0].ID != meta.ID || list[0].Name != "persisted" || list[0].Chunks != 2 {
		t.Fatalf("reopened List = %+v", list)
	}
	gotMeta, chunks, err := reopened.Get(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[0].Vector[0] != 0.5 || chunks[1].Text != "second" {
		t.Fatalf("reopened chunks = %+v", chunks)
	}
	if len(gotMeta.Files) != 1 || gotMeta.Files[0].ID != fm.ID || gotMeta.Bytes != fm.Bytes {
		t.Fatalf("reopened meta = %+v", gotMeta)
	}
	matches, err := reopened.Search(meta.ID, []float64{1, 0, 0}, 1)
	if err != nil || len(matches) != 1 || matches[0].Text != "first" {
		t.Fatalf("reopened search = %+v, err = %v", matches, err)
	}

	// The persisted file is the documented shape and holds no temp file.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != meta.ID+".json" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("rag dir = %v, want only the store file", names)
	}
	raw, err := os.ReadFile(filepath.Join(dir, meta.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version":1`, `"store":`, `"chunks":`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("store file missing %s: %s", want, raw)
		}
	}
}

func TestStoreListNewestFirst(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.Create("first", "bge")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := st.Create("second", "bge")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := st.Append(first.ID, "f.md", []Chunk{{Text: "x", Vector: []float32{1}}}); err != nil {
		t.Fatal(err)
	}
	list := st.List()
	if len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("List order = %+v, want updated store first", list)
	}
}

func TestStoreRejectsBadIDs(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "vs_short", "vs_GGGGGGGGGGGG", "../hub", "vs_000000000000/..", "vs_000000000000"} {
		if st.Has(id) {
			t.Fatalf("Has(%q) = true", id)
		}
		if _, _, err := st.Get(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get(%q) err = %v, want ErrNotFound", id, err)
		}
		if err := st.Delete(id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Delete(%q) err = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := Open("  "); err == nil {
		t.Fatal("Open with an empty dir succeeded")
	}
}
