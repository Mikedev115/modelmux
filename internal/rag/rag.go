// Package rag stores retrieval-augmented-generation document chunks on disk.
// One JSON file per vector store keeps an ingest atomic and leaves the whole
// directory readable without a database server.
package rag

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned when an id does not name a store file on disk, or is
// not shaped like a store id this package could have written.
var ErrNotFound = errors.New("rag: store not found")

var storeIDRe = regexp.MustCompile(`^vs_[0-9a-f]{12}$`)

// StoreMeta is what one vector store knows about itself. Files is the list of
// documents appended to it; Chunks and Bytes are the running totals.
type StoreMeta struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	EmbeddingModel string     `json:"embedding_model"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Files          []FileMeta `json:"files"`
	Chunks         int        `json:"chunks"`
	Bytes          int64      `json:"bytes"`
}

// FileMeta is one ingested document. Bytes is the sum of its chunk text sizes
// because chunks are what the store receives and counts.
type FileMeta struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	Bytes     int64     `json:"bytes"`
	Chunks    int       `json:"chunks"`
	CreatedAt time.Time `json:"created_at"`
}

// Chunk is one searchable passage with its embedding vector.
type Chunk struct {
	ID     string    `json:"id"`
	FileID string    `json:"file_id"`
	Seq    int       `json:"seq"`
	Text   string    `json:"text"`
	Vector []float32 `json:"vector"`
}

// Match is one ranked search hit.
type Match struct {
	FileID   string  `json:"file_id"`
	Filename string  `json:"filename"`
	Score    float64 `json:"score"`
	Text     string  `json:"text"`
}

// storeFile is the on-disk shape of <dir>/<store>.json.
type storeFile struct {
	Version int       `json:"version"`
	Store   StoreMeta `json:"store"`
	Chunks  []Chunk   `json:"chunks"`
}

// Store is the rag directory. The mutex covers reads as well as writes so a
// concurrent ingest cannot observe a half-updated store and two writers cannot
// choose the same id.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open points at dir. The directory is created on the first write rather than
// here, so a hub can start with a rag directory that does not exist yet.
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("rag: directory is empty")
	}
	return &Store{dir: filepath.Clean(dir)}, nil
}

// ValidStoreID reports whether id is shaped like a store id this package can
// open. It is checked before an id is turned into a path, so a request id can
// never walk out of the rag directory.
func ValidStoreID(id string) bool {
	return storeIDRe.MatchString(id)
}

func newHexID(prefix string) (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

func (s *Store) path(id string) string {
	return filepath.Join(s.dir, id+".json")
}

func (s *Store) loadLocked(id string) (storeFile, error) {
	if !ValidStoreID(id) {
		return storeFile{}, ErrNotFound
	}
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return storeFile{}, ErrNotFound
		}
		return storeFile{}, err
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return storeFile{}, fmt.Errorf("rag: read store %s: %w", id, err)
	}
	if f.Store.Files == nil {
		f.Store.Files = []FileMeta{}
	}
	if f.Chunks == nil {
		f.Chunks = []Chunk{}
	}
	return f, nil
}

// saveLocked writes the store through a temp file in the same directory and a
// rename, so a crash mid-write leaves the previous complete store in place.
func (s *Store) saveLocked(f storeFile) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f.Version = 1
	if f.Store.Files == nil {
		f.Store.Files = []FileMeta{}
	}
	if f.Chunks == nil {
		f.Chunks = []Chunk{}
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.dir, ".vs-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, s.path(f.Store.ID))
	}
	if werr != nil {
		_ = os.Remove(name)
		return werr
	}
	return nil
}

// List returns every readable store, newest first and then by id so the order
// does not depend on directory iteration.
func (s *Store) List() []StoreMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []StoreMeta{}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "vs_") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !ValidStoreID(id) {
			continue
		}
		f, err := s.loadLocked(id)
		if err != nil {
			continue
		}
		out = append(out, f.Store)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a store's metadata and its chunks.
func (s *Store) Get(id string) (StoreMeta, []Chunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.loadLocked(id)
	if err != nil {
		return StoreMeta{}, nil, err
	}
	return f.Store, append([]Chunk(nil), f.Chunks...), nil
}

// Create writes a new empty store.
func (s *Store) Create(name, embeddingModel string) (StoreMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for attempt := 0; attempt < 5; attempt++ {
		id, err := newHexID("vs_")
		if err != nil {
			return StoreMeta{}, err
		}
		if _, err := os.Stat(s.path(id)); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return StoreMeta{}, err
		}
		meta := StoreMeta{
			ID:             id,
			Name:           name,
			EmbeddingModel: embeddingModel,
			CreatedAt:      now,
			UpdatedAt:      now,
			Files:          []FileMeta{},
		}
		if err := s.saveLocked(storeFile{Version: 1, Store: meta, Chunks: []Chunk{}}); err != nil {
			return StoreMeta{}, err
		}
		return meta, nil
	}
	return StoreMeta{}, errors.New("rag: could not allocate a store id")
}

// Append adds one file's chunks to a store, assigning the chunk ids and
// sequence numbers itself. Every vector must have the same dimension as the
// store's first chunk, because cosine similarity against a differently-sized
// query would otherwise fail at search time instead of at ingest.
func (s *Store) Append(id, filename string, chunks []Chunk) (FileMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(chunks) == 0 {
		return FileMeta{}, errors.New("rag: no chunks to append")
	}
	f, err := s.loadLocked(id)
	if err != nil {
		return FileMeta{}, err
	}
	dim := 0
	if len(f.Chunks) > 0 {
		dim = len(f.Chunks[0].Vector)
	}
	if dim == 0 {
		dim = len(chunks[0].Vector)
	}
	if dim == 0 {
		return FileMeta{}, errors.New("rag: chunk vector is empty")
	}
	for _, c := range chunks {
		if len(c.Vector) != dim {
			return FileMeta{}, fmt.Errorf("rag: vector dimension %d does not match store dimension %d", len(c.Vector), dim)
		}
	}

	var fileID string
	for attempt := 0; attempt < 5; attempt++ {
		candidate, err := newHexID("file_")
		if err != nil {
			return FileMeta{}, err
		}
		clash := false
		for _, fm := range f.Store.Files {
			if fm.ID == candidate {
				clash = true
				break
			}
		}
		if !clash {
			fileID = candidate
			break
		}
	}
	if fileID == "" {
		return FileMeta{}, errors.New("rag: could not allocate a file id")
	}

	now := time.Now().UTC()
	fileHex := strings.TrimPrefix(fileID, "file_")
	var bytes int64
	newChunks := make([]Chunk, len(chunks))
	for i, c := range chunks {
		bytes += int64(len(c.Text))
		newChunks[i] = Chunk{
			ID:     fmt.Sprintf("chunk_%s_%06d", fileHex, i),
			FileID: fileID,
			Seq:    i,
			Text:   c.Text,
			Vector: append([]float32(nil), c.Vector...),
		}
	}
	fm := FileMeta{ID: fileID, Filename: filename, Bytes: bytes, Chunks: len(newChunks), CreatedAt: now}
	f.Store.Files = append(f.Store.Files, fm)
	f.Chunks = append(f.Chunks, newChunks...)
	f.Store.Chunks = len(f.Chunks)
	f.Store.Bytes += bytes
	f.Store.UpdatedAt = now
	if f.Store.CreatedAt.IsZero() {
		f.Store.CreatedAt = now
	}
	if err := s.saveLocked(f); err != nil {
		return FileMeta{}, err
	}
	return fm, nil
}

// Search ranks a store's chunks by cosine similarity to vector. topK <= 0
// means the default 10; ties break on chunk id so equal scores keep a stable
// order across runs.
func (s *Store) Search(id string, vector []float64, topK int) ([]Match, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if topK <= 0 {
		topK = 10
	}
	f, err := s.loadLocked(id)
	if err != nil {
		return nil, err
	}
	matches := make([]Match, 0, len(f.Chunks))
	if len(f.Chunks) == 0 {
		return matches, nil
	}
	if len(vector) == 0 {
		return nil, errors.New("rag: query vector is empty")
	}
	names := make(map[string]string, len(f.Store.Files))
	for _, fm := range f.Store.Files {
		names[fm.ID] = fm.Filename
	}
	type scored struct {
		id    string
		match Match
	}
	all := make([]scored, 0, len(f.Chunks))
	for _, c := range f.Chunks {
		if len(c.Vector) != len(vector) {
			return nil, fmt.Errorf("rag: query dimension %d does not match store dimension %d", len(vector), len(c.Vector))
		}
		var dot, qn, cn float64
		for i, q := range vector {
			v := float64(c.Vector[i])
			dot += q * v
			qn += q * q
			cn += v * v
		}
		score := 0.0
		if qn > 0 && cn > 0 {
			score = dot / (math.Sqrt(qn) * math.Sqrt(cn))
		}
		all = append(all, scored{
			id: c.ID,
			match: Match{
				FileID:   c.FileID,
				Filename: names[c.FileID],
				Score:    score,
				Text:     c.Text,
			},
		})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].match.Score != all[j].match.Score {
			return all[i].match.Score > all[j].match.Score
		}
		return all[i].id < all[j].id
	})
	if len(all) > topK {
		all = all[:topK]
	}
	for _, sc := range all {
		matches = append(matches, sc.match)
	}
	return matches, nil
}

// Delete removes a store file.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidStoreID(id) {
		return ErrNotFound
	}
	if err := os.Remove(s.path(id)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

// Has reports whether a store file exists.
func (s *Store) Has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ValidStoreID(id) {
		return false
	}
	info, err := os.Stat(s.path(id))
	return err == nil && !info.IsDir()
}

// ChunkText splits text into chunks of at most chunkChars runes. Paragraph
// breaks are preferred split points; a paragraph longer than chunkChars (Thai
// text with no spaces is the case that makes this necessary) is cut on rune
// boundaries so it can never become one giant chunk. Each chunk after the
// first starts with the last overlap runes of the chunk before it; the final
// chunk ends at the end of the text.
func ChunkText(text string, chunkChars, overlap int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if chunkChars <= 0 {
		chunkChars = 2000
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= chunkChars {
		overlap = chunkChars - 1
	}
	runes := []rune(text)
	if len(runes) <= chunkChars {
		return []string{text}
	}
	var chunks []string
	for start := 0; start < len(runes); {
		if len(runes)-start <= chunkChars {
			chunk := string(runes[start:])
			if strings.TrimSpace(chunk) != "" {
				chunks = append(chunks, chunk)
			}
			break
		}
		end := start + chunkChars
		// Prefer the last paragraph break in the window, but only when the
		// chunk still carries more than the overlap the next chunk repeats.
		cut := -1
		for i := end - 2; i > start+overlap; i-- {
			if runes[i] == '\n' && runes[i+1] == '\n' {
				cut = i
				break
			}
		}
		if cut > start {
			end = cut
		}
		chunk := string(runes[start:end])
		if strings.TrimSpace(chunk) != "" {
			chunks = append(chunks, chunk)
		}
		if end >= len(runes) {
			break
		}
		next := end - overlap
		if next <= start {
			next = start + 1
		}
		start = next
	}
	return chunks
}
