package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

var activityActions = []string{
	"project_created", "project_deleted", "project_archived", "project_restored",
	"settings_changed", "draft_created", "draft_edited", "draft_deleted",
	"artifact_uploaded", "artifact_rejected", "release_published", "release_withdrawn",
	"artifact_script_updated", "artifact_script_removed",
	"credential_created", "credential_edited", "credential_revoked", "credential_hidden", "rotation_started", "rotation_completed",
	"signing_created", "signing_revoked",
	"share_created", "share_revoked",
	"backup_settings_changed", "backup_uploaded", "backup_duplicate", "backup_downloaded", "backup_deleted", "backup_pruned",
}

func webActivity(project, action, subject string) store.Activity {
	return store.Activity{
		Project: project, Action: action, Subject: subject, Source: "web", Result: "success", At: time.Now().Unix(),
	}
}

func releaseActivity(v release, action string, credential store.Credential) store.Activity {
	event := webActivity(v.Project, action, v.Tag)
	event.Tag = v.Tag
	if credential.ID != "" {
		event.Source, event.Actor, event.ActorID = "actions", credential.Name, credential.ID
		event.CIPlatform = v.CIPlatform
	}
	return event
}

func (a *app) recordRejectedArtifact(ctx context.Context, v release, credential store.Credential, err error) {
	var invalid *apiError
	if !errors.As(err, &invalid) || invalid.status < 400 || invalid.status >= 500 {
		return
	}
	event := releaseActivity(v, "artifact_rejected", credential)
	event.Result, event.Code = "rejected", invalid.code
	// A rejection should still be returned if recording it fails.
	if err := a.db.AddActivity(ctx, event); err != nil {
		log.Printf("Release Dispatcher: could not record artifact rejection: %v", err)
	}
}

func (a *app) listActivity(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := store.ActivityFilter{Project: query.Get("project"), Action: query.Get("action")}
	var valid bool
	filter.From, valid = activityTime(query.Get("from"))
	if !valid {
		problem(w, 400, "invalid_filters", "请检查操作记录的开始时间。")
		return
	}
	filter.To, valid = activityTime(query.Get("to"))
	if !valid || (filter.To != 0 && filter.To <= filter.From) ||
		(filter.Project != "" && !slugPattern.MatchString(filter.Project)) ||
		(filter.Action != "" && !oneOf(filter.Action, activityActions...)) {
		problem(w, 400, "invalid_filters", "请检查操作记录筛选条件。")
		return
	}
	offset := pageOffset(r)
	items, err := a.db.Activities(r.Context(), filter, offset, 51)
	if err != nil {
		internal(w, err)
		return
	}
	writePage(w, items, offset)
}

func activityTime(value string) (int64, bool) {
	if value == "" {
		return 0, true
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	return parsed, err == nil && parsed > 0 && parsed <= 253402300799
}
