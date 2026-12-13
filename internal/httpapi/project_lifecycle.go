package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const archivedProjectMessage = "项目已归档，请先恢复项目。"

func archivedProject() error {
	return issue(409, "project_archived", archivedProjectMessage)
}

func (a *app) setProjectArchive(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Archived       *bool
		ConfirmProject string
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	slug := r.PathValue("project")
	if input.Archived == nil || (*input.Archived && input.ConfirmProject != slug) {
		problem(w, 400, "invalid_archive_confirmation", "请确认项目标识和归档操作。")
		return
	}
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		p, err := tx.Project(ctx, slug)
		if err != nil || (p.ArchivedAt != nil) == *input.Archived {
			return err
		}
		var archivedAt *int64
		action := "project_restored"
		if *input.Archived {
			now := time.Now().Unix()
			archivedAt, action = &now, "project_archived"
		}
		if err := tx.SetProjectArchive(ctx, slug, archivedAt); err != nil {
			return err
		}
		return tx.AddActivity(ctx, webActivity(slug, action, slug))
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) deleteProject(w http.ResponseWriter, r *http.Request) {
	var input struct{ ConfirmProject string }
	if !decodeJSON(w, r, &input) {
		return
	}
	slug := r.PathValue("project")
	if input.ConfirmProject != slug {
		problem(w, 400, "invalid_project_confirmation", "请输入该项目的标识确认删除。")
		return
	}
	ctx := r.Context()
	var digests []string
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		if _, err := tx.Project(ctx, slug); err != nil {
			return err
		}
		build, err := tx.HighestPublishedBuild(ctx, slug)
		if err != nil {
			return err
		}
		if build >= 0 {
			return issue(409, "project_has_releases", "此项目有发布历史，请使用归档。")
		}
		hasBackups, err := tx.HasDeviceBackups(ctx, slug)
		if err != nil {
			return err
		}
		if hasBackups {
			return issue(409, "project_has_backups", "此项目仍有设备备份，请归档项目或先删除备份。")
		}
		digests, err = tx.DeleteProject(ctx, slug)
		if err != nil {
			return err
		}
		return tx.AddActivity(ctx, webActivity(slug, "project_deleted", slug))
	})
	if err != nil {
		report(w, err)
		return
	}
	a.removeUnreferencedArtifacts(context.WithoutCancel(ctx), digests)
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) removeUnreferencedArtifacts(ctx context.Context, digests []string) {
	if len(digests) == 0 {
		return
	}
	// Recheck after the deletion commits. Uploads persist blobs in a write transaction too.
	if err := a.db.Transaction(ctx, func(tx *store.Store) error {
		for _, digest := range digests {
			if !digestPattern.MatchString(digest) {
				continue
			}
			referenced, err := tx.ArtifactReferenced(ctx, digest)
			if err != nil {
				return err
			}
			if !referenced {
				if err := os.Remove(filepath.Join(a.dir, digest)); err != nil && !errors.Is(err, os.ErrNotExist) {
					log.Printf("Release Dispatcher: could not remove unreferenced project artifact: %v", err)
				}
			}
		}
		return nil
	}); err != nil {
		log.Printf("Release Dispatcher: could not clean deleted project artifacts: %v", err)
	}
}
