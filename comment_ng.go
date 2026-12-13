package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

const maxCommentNGEntries = 2048
const maxCommentNGBytes = 4 << 20

// Both anonymous formats use exactly 27 ASCII letters, digits, underscores
// or hyphens. Only the newer form includes the nvc: prefix.
func validAnonymousID(id string) bool {
	id = strings.TrimPrefix(id, "nvc:")
	if len(id) != 27 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type commentAuthor struct {
	ID    string `json:"id"`
	Video string `json:"video,omitempty"`
}

// Validate the common video once per response. A missing or invalid scope
// disables anonymous matching while leaving public account IDs usable.
type commentScope string

func scopeForVideo(video string) commentScope {
	if nicourl.IsVideoID(video) && watchSegment.MatchString(video) {
		return commentScope(video)
	}
	return ""
}

func validPublicID(id string) bool {
	return numeric(id, 20) && id[0] != '0'
}

func (a commentAuthor) valid() bool {
	if a.Video == "" {
		return validPublicID(a.ID)
	}
	return scopeForVideo(a.Video) != "" && validAnonymousID(a.ID)
}

func authorForComment(video string, raw json.RawMessage, commands []string) commentAuthor {
	var id string
	// Unknown or absent userId values must not affect other comments in the response.
	if json.Unmarshal(raw, &id) != nil {
		return commentAuthor{}
	}
	return scopeForVideo(video).author(id, commands)
}

func (scope commentScope) author(id string, commands []string) commentAuthor {
	// Keep the exact token and the canonical video ID for 184 comments.
	if strings.HasPrefix(id, "nvc:") || slices.Contains(commands, "184") {
		if scope != "" && validAnonymousID(id) {
			return commentAuthor{ID: id, Video: string(scope)}
		}
	} else if validPublicID(id) {
		return commentAuthor{ID: id}
	}
	return commentAuthor{}
}

type commentNG struct {
	path     string
	blocked  map[commentAuthor]bool
	entries  []commentAuthor
	metadata map[commentAuthor]commentNGMetadata
}

type commentNGMetadata struct {
	Title   string    `json:"title,omitempty"`
	AddedAt time.Time `json:"addedAt,omitzero"`
}
type commentNGRecord struct {
	commentAuthor
	commentNGMetadata
}

func loadCommentNG(path string) (commentNG, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return commentNG{path: path}, nil
	}
	if err != nil {
		return commentNG{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCommentNGBytes+1))
	var entries []commentNGRecord
	if err != nil || len(data) > maxCommentNGBytes || json.Unmarshal(data, &entries) != nil ||
		entries == nil || len(entries) > maxCommentNGEntries {
		return commentNG{}, errors.New("invalid comment NG settings")
	}
	blocked := make(map[commentAuthor]bool, len(entries))
	metadata := make(map[commentAuthor]commentNGMetadata, len(entries))
	for _, record := range entries {
		a := record.commentAuthor
		if !a.valid() {
			return commentNG{}, errors.New("invalid comment author in NG settings")
		}
		blocked[a] = true
		metadata[a] = record.commentNGMetadata
	}
	return commentNG{path: path, blocked: blocked, entries: sortedCommentAuthors(blocked), metadata: metadata}, nil
}

func sortedCommentAuthors(blocked map[commentAuthor]bool) []commentAuthor {
	out := make([]commentAuthor, 0, len(blocked))
	for a := range blocked {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b commentAuthor) int {
		if n := strings.Compare(a.Video, b.Video); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (ng *commentNG) change(a commentAuthor, block bool) error {
	return ng.changeWithDetails(a, block, "", time.Now())
}

func (ng *commentNG) changeWithDetails(a commentAuthor, block bool, title string, now time.Time) error {
	if ng.path == "" || !a.valid() {
		return errors.New("invalid comment NG change")
	}
	return settingsfile.WithLock(ng.path, func() error {
		latest, err := loadCommentNG(ng.path)
		if err != nil {
			return err
		}
		if latest.blocked[a] != block {
			if block {
				if len(latest.blocked) >= maxCommentNGEntries {
					return errors.New("comment NG limit reached")
				}
				if latest.blocked == nil {
					latest.blocked = make(map[commentAuthor]bool)
					latest.metadata = make(map[commentAuthor]commentNGMetadata)
				}
				latest.blocked[a] = true
				titleRunes := []rune(strings.TrimSpace(title))
				latest.metadata[a] = commentNGMetadata{Title: string(titleRunes[:min(len(titleRunes), 200)]), AddedAt: now.UTC()}
			} else {
				delete(latest.blocked, a)
				delete(latest.metadata, a)
			}
			latest.entries = sortedCommentAuthors(latest.blocked)
			records := make([]commentNGRecord, 0, len(latest.entries))
			for _, author := range latest.entries {
				records = append(records, commentNGRecord{author, latest.metadata[author]})
			}
			data, err := json.Marshal(records)
			if err != nil {
				return err
			}
			if err := settingsfile.Write(ng.path, data); err != nil {
				return err
			}
		}
		*ng = latest
		return nil
	})
}
