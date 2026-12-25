package git

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// ConflictKind describes how the two sides disagree about a file.
type ConflictKind string

const (
	KindContent         ConflictKind = "content"
	KindAddAdd          ConflictKind = "add_add"
	KindDeletedByOurs   ConflictKind = "deleted_by_ours"
	KindDeletedByTheirs ConflictKind = "deleted_by_theirs"
	KindOther           ConflictKind = "other"
)

// Snapshot holds every blob needed for a set of conflicted files, read in one git process.
type Snapshot struct {
	repoDir  string
	unmerged map[string]map[int]string
	blobs    map[string][]byte
}

// NewSnapshot loads the merge stages of the given files.
func NewSnapshot(ctx context.Context, repoDir string, files []string) (*Snapshot, error) {
	unmerged, err := listUnmerged(ctx, repoDir)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, file := range files {
		for _, id := range unmerged[cleanPath(file)] {
			ids = append(ids, id)
		}
	}
	blobs, err := ReadBlobs(ctx, repoDir, ids)
	if err != nil {
		return nil, err
	}
	return &Snapshot{repoDir: repoDir, unmerged: unmerged, blobs: blobs}, nil
}

// Versions returns the base, ours and theirs content of one conflicted file.
func (s *Snapshot) Versions(filename string) (ConflictData, error) {
	name := cleanPath(filename)
	stages := s.unmerged[name]
	if len(stages) == 0 {
		return extractInlineVersions(s.repoDir, name)
	}
	data := ConflictData{FileName: name, Source: SourceStaged, Regions: []ConflictRegion{}, Kind: kindOf(stages)}
	for stage, target := range map[int]*string{1: &data.BaseVersion, 2: &data.OurVersion, 3: &data.TheirVersion} {
		id, present := stages[stage]
		if !present {
			continue
		}
		content, ok := s.blobs[id]
		if !ok {
			return data, &MissingStageError{Repository: s.repoDir, File: name, Stage: stage, Err: fmt.Errorf("blob %s is not readable", id)}
		}
		*target = string(content)
	}
	return data, nil
}

func kindOf(stages map[int]string) ConflictKind {
	_, base := stages[1]
	_, ours := stages[2]
	_, theirs := stages[3]
	switch {
	case base && ours && theirs:
		return KindContent
	case ours && theirs:
		return KindAddAdd
	case base && theirs:
		return KindDeletedByOurs
	case base && ours:
		return KindDeletedByTheirs
	default:
		return KindOther
	}
}

// ExtractConflictVersions reads one file; use a Snapshot when reading several.
func ExtractConflictVersions(ctx context.Context, repoDir, filename string) (ConflictData, error) {
	if err := ctx.Err(); err != nil {
		return ConflictData{}, err
	}
	name := cleanPath(filename)
	if err := validateGitArg("file", name); err != nil {
		return ConflictData{}, err
	}
	snapshot, err := NewSnapshot(ctx, repoDir, []string{name})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ConflictData{}, ctxErr
		}
		return extractInlineVersions(repoDir, name)
	}
	return snapshot.Versions(name)
}

func cleanPath(name string) string {
	return strings.ReplaceAll(filepath.ToSlash(strings.TrimSpace(name)), `\`, "/")
}

// ReadBlobs reads objects by id through a single `git cat-file --batch`.
func ReadBlobs(ctx context.Context, repoDir string, ids []string) (map[string][]byte, error) {
	blobs := make(map[string][]byte, len(ids))
	if len(ids) == 0 {
		return blobs, nil
	}
	var request bytes.Buffer
	for _, id := range ids {
		if _, queued := blobs[id]; queued {
			continue
		}
		blobs[id] = nil
		request.WriteString(id)
		request.WriteByte('\n')
	}
	out, err := run(ctx, repoDir, request.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	clear(blobs)
	reader := bufio.NewReader(bytes.NewReader(out))
	for {
		header, err := reader.ReadString('\n')
		if err == io.EOF {
			return blobs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read git object header: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			continue
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("invalid git object size %q", fields[2])
		}
		content := make([]byte, size)
		if _, err := io.ReadFull(reader, content); err != nil {
			return nil, fmt.Errorf("read git object %s: %w", fields[0], err)
		}
		if _, err := reader.Discard(1); err != nil {
			return nil, fmt.Errorf("read git object %s: %w", fields[0], err)
		}
		blobs[fields[0]] = content
	}
}
