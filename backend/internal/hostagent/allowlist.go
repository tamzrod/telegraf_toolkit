package hostagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tamzrod/telegraf_toolkit/backend/internal/runtimecontract"
)

// TelegrafBaselineVersion is the only accepted Telegraf baseline
// (ADR-0001, runtime contract section 15.1).
const TelegrafBaselineVersion = "1.40.1"

// telegrafRepository is the only accepted runtime image repository.
const telegrafRepository = "docker.io/library/telegraf"

// AllowListEntry is one human-reviewed, digest-pinned image.
type AllowListEntry struct {
	Reference  string `json:"reference"`
	Name       string `json:"name"`
	Digest     string `json:"digest"`
	Version    string `json:"version"`
	Platform   string `json:"platform"`
	Source     string `json:"source"`
	RecordedAt string `json:"recorded_at"`
	RecordedBy string `json:"recorded_by"`
}

// ImageAllowList is the installation's approved runtime images. It is
// human-reviewed and changed outside the API; the agent refuses any reference
// that is not on it (runtime contract section 15.1).
type ImageAllowList struct {
	Version int              `json:"version"`
	Images  []AllowListEntry `json:"images"`
}

// LoadImageAllowList reads and validates an allow-list file. Validation is
// strict: a tag-only reference, a repository other than the official Telegraf
// image, a version other than the pinned baseline or a digest/name mismatch
// makes the whole file invalid, so a partially wrong allow-list cannot be used.
func LoadImageAllowList(path string) (ImageAllowList, error) {
	if strings.TrimSpace(path) == "" {
		return ImageAllowList{}, errors.New("image allow-list path is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ImageAllowList{}, fmt.Errorf("read image allow-list: %w", err)
	}
	var list ImageAllowList
	if err := json.Unmarshal(raw, &list); err != nil {
		return ImageAllowList{}, fmt.Errorf("parse image allow-list: %w", err)
	}
	if err := list.Validate(); err != nil {
		return ImageAllowList{}, err
	}
	return list, nil
}

// Validate checks every entry and requires at least one.
func (l ImageAllowList) Validate() error {
	if l.Version != 1 {
		return fmt.Errorf("image allow-list version %d is not supported", l.Version)
	}
	if len(l.Images) == 0 {
		return errors.New("image allow-list is empty")
	}
	for i, entry := range l.Images {
		if err := entry.Validate(); err != nil {
			return fmt.Errorf("image allow-list entry %d: %w", i, err)
		}
	}
	return nil
}

// Validate checks one entry against the pinned baseline.
func (e AllowListEntry) Validate() error {
	ref, err := runtimecontract.ParseImageReference(e.Reference)
	if err != nil {
		return err
	}
	if ref.Name != telegrafRepository {
		return fmt.Errorf("repository %q is not the official Telegraf image %q", ref.Name, telegrafRepository)
	}
	if e.Name != "" && e.Name != ref.Name {
		return fmt.Errorf("name %q does not match the reference", e.Name)
	}
	if e.Digest != "" && e.Digest != ref.Digest {
		return fmt.Errorf("digest %q does not match the reference", e.Digest)
	}
	if e.Version != TelegrafBaselineVersion {
		return fmt.Errorf("version %q is not the pinned baseline %q", e.Version, TelegrafBaselineVersion)
	}
	if strings.TrimSpace(e.Source) == "" || strings.TrimSpace(e.RecordedAt) == "" {
		return errors.New("an entry requires its provenance source and record date")
	}
	if _, err := time.Parse("2006-01-02", e.RecordedAt); err != nil {
		return fmt.Errorf("recorded_at %q must be YYYY-MM-DD", e.RecordedAt)
	}
	return nil
}

// Verify reports whether the reference is on the allow-list. The comparison is
// on the exact repository and digest; a tag or a different digest is refused.
func (l ImageAllowList) Verify(ref runtimecontract.ImageReference) error {
	for _, entry := range l.Images {
		approved, err := runtimecontract.ParseImageReference(entry.Reference)
		if err != nil {
			continue
		}
		if approved.Name == ref.Name && approved.Digest == ref.Digest {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", runtimecontract.ErrImageNotAllowed, ref.String())
}

// References returns the approved references, for capabilities reporting.
func (l ImageAllowList) References() []string {
	out := make([]string, 0, len(l.Images))
	for _, entry := range l.Images {
		out = append(out, entry.Reference)
	}
	return out
}
