package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

type projectOverview struct {
	projectResponse
	HasBackups    bool              `json:"hasBackups,omitempty"`
	Current       *releaseReference `json:"current"`
	LatestDraft   *releaseReference `json:"latestDraft"`
	DraftCheck    string            `json:"draftCheck,omitempty"`
	Drafts        int               `json:"drafts"`
	Available     int               `json:"available"`
	Withdrawn     int               `json:"withdrawn"`
	LastPublished *int64            `json:"lastPublished"`
}

type releaseReference struct {
	Tag       string `json:"tag"`
	Build     int    `json:"build"`
	Published *int64 `json:"published"`
}

func reference(v release) *releaseReference {
	return &releaseReference{v.Tag, v.Build, v.Published}
}

func projectOverviews(ctx context.Context, db *store.Store, rows []project) ([]projectOverview, error) {
	items := make([]projectOverview, len(rows))
	if len(rows) == 0 {
		return items, nil
	}
	bySlug := make(map[string]*projectOverview, len(rows))
	slugs := make([]string, 0, len(rows))
	for i, p := range rows {
		items[i].projectResponse = describeProject(p)
		bySlug[p.Slug] = &items[i]
		slugs = append(slugs, p.Slug)
	}
	counts, err := db.ProjectCounts(ctx, slugs)
	if err != nil {
		return nil, err
	}
	for _, count := range counts {
		item := bySlug[count.Project]
		item.Drafts, item.Available, item.Withdrawn = count.Drafts, count.Available, count.Withdrawn
		item.LastPublished = count.LastPublished
	}
	releases, err := db.OverviewReleases(ctx, slugs)
	if err != nil {
		return nil, err
	}
	for _, v := range releases {
		item := bySlug[v.Project]
		if v.Published == nil {
			item.LatestDraft = reference(v)
			item.DraftCheck = checkStatus(item.project, v)
		} else if item.ArchivedAt == nil {
			item.Current = reference(v)
		}
	}
	return items, nil
}

func (a *app) listProjects(w http.ResponseWriter, r *http.Request) {
	offset := pageOffset(r)
	query := r.URL.Query()
	search, target, status := strings.TrimSpace(query.Get("q")), query.Get("target"), query.Get("status")
	_, validTarget := store.LookupReleaseTarget(target)
	if len(search) > 320 || (target != "" && !validTarget) || (status != "" && status != "archived") {
		problem(w, 400, "invalid_filters", "请检查项目筛选条件。")
		return
	}
	ctx := r.Context()
	rows, err := a.db.Projects(ctx, search, target, status == "archived", offset, 51)
	if err != nil {
		internal(w, err)
		return
	}
	items, err := projectOverviews(ctx, a.db, rows)
	if err != nil {
		internal(w, err)
		return
	}
	writePage(w, items, offset)
}

func (a *app) projectOverview(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	items, err := projectOverviews(r.Context(), a.db, []project{p})
	if err != nil {
		internal(w, err)
		return
	}
	items[0].HasBackups, err = a.db.HasDeviceBackups(r.Context(), p.Slug)
	if err != nil {
		internal(w, err)
		return
	}
	jsonResponse(w, 200, items[0])
}
