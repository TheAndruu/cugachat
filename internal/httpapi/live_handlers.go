package httpapi

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"

	"cugachat/internal/auth"
	"cugachat/internal/livewire"
	"cugachat/internal/store"
)

const livePageSize = 20

// liveFeed returns a page of the user's feed, newest first. ?before=<id>
// continues after the last entry of the previous page.
func (s *Server) liveFeed(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	entries, err := s.Store.ListLiveEntries(r.Context(), u.ID, before, livePageSize+1)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	more := len(entries) > livePageSize
	if more {
		entries = entries[:livePageSize]
	}
	sources, err := s.Store.LiveSourcesFor(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	following := 0
	for _, src := range sources {
		if src.Following {
			following++
		}
	}
	st, err := s.Live.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "more": more, "following": following, "status": st})
}

func (s *Server) liveUnread(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.LiveUnread(r.Context(), auth.UserFrom(r.Context()).ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"unread": n})
}

func (s *Server) liveOpened(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.SetLiveOpened(r.Context(), auth.UserFrom(r.Context()).ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) liveImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	name, err := s.Store.LiveEntryImage(r.Context(), auth.UserFrom(r.Context()).ID, id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=604800, immutable") // entries never change
	http.ServeFile(w, r, filepath.Join(s.Live.ImagesDir, filepath.Base(name)))
}

// liveSettings returns the user's sources, the admin's suggestions and the
// excluded topics.
func (s *Server) liveSettings(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	sources, err := s.Store.LiveSourcesFor(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	excludes, err := s.Store.LiveExcludes(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st, err := s.Live.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources, "excludes": excludes, "status": st})
}

// liveAllowed refuses new sources while Live Wire is off, except from admins,
// who set up suggestions before turning it on. Removing one is always fine.
func (s *Server) liveAllowed(w http.ResponseWriter, r *http.Request) bool {
	sys, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !sys.LiveEnabled && !auth.UserFrom(r.Context()).IsAdmin() {
		writeError(w, http.StatusForbidden, "Live Wire is turned off")
		return false
	}
	return true
}

func (s *Server) liveSourceError(w http.ResponseWriter, r *http.Request, err error) {
	var refused *livewire.RefusedError
	if errors.As(err, &refused) {
		writeError(w, http.StatusUnprocessableEntity, refused.Reason)
		return
	}
	s.internalError(w, r, err)
}

// livePreview checks an address and returns the sources it offers.
func (s *Server) livePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !s.liveAllowed(w, r) || !readJSON(w, r, &req) {
		return
	}
	feeds, err := s.Live.Probe(r.Context(), req.URL)
	if err != nil {
		s.liveSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"feeds": feeds})
}

// confirmLiveSource reads the source's address in the request body and makes sure
// that it passes the checks: only that can be added, not whatever is sent.
func (s *Server) confirmLiveSource(w http.ResponseWriter, r *http.Request) *livewire.Preview {
	var req struct {
		URL string `json:"url"`
	}
	if !s.liveAllowed(w, r) || !readJSON(w, r, &req) {
		return nil
	}
	p, err := s.Live.Confirm(r.Context(), req.URL)
	if err != nil {
		s.liveSourceError(w, r, err)
		return nil
	}
	return p
}

func (s *Server) liveAddSource(w http.ResponseWriter, r *http.Request) {
	p := s.confirmLiveSource(w, r)
	if p == nil {
		return
	}
	if err := s.Store.AddLiveSource(r.Context(), auth.UserFrom(r.Context()).ID, p.Source()); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.liveSettings(w, r)
}

// liveFollow turns on one of the admin's suggestions.
func (s *Server) liveFollow(w http.ResponseWriter, r *http.Request) {
	if !s.liveAllowed(w, r) {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.FollowSuggestedLiveSource(r.Context(), auth.UserFrom(r.Context()).ID, id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.liveSettings(w, r)
}

func (s *Server) liveUnfollow(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.UnfollowLiveSource(r.Context(), auth.UserFrom(r.Context()).ID, id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.liveSettings(w, r)
}

func (s *Server) liveChangeExcludes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	list, err := s.Store.ChangeLiveExcludes(r.Context(), auth.UserFrom(r.Context()).ID, req.Add, req.Remove)
	if errors.Is(err, store.ErrTooManyExcludes) {
		writeError(w, http.StatusBadRequest, "that's too many excluded topics; remove some first")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"excludes": list})
}

// --- admin ---

// adminLive returns the state of Live Wire, the suggested sources and recent
// refreshes. It never shows sources that people added themselves.
func (s *Server) adminLive(w http.ResponseWriter, r *http.Request) {
	st, err := s.Live.Status(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sources, err := s.Store.SuggestedLiveSources(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	runs, err := s.Store.ListLiveRuns(r.Context(), 12)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": st, "sources": sources, "runs": runs})
}

func (s *Server) adminLiveRun(w http.ResponseWriter, r *http.Request) {
	if err := s.Live.RunNow(r.Context()); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) adminLiveAddSource(w http.ResponseWriter, r *http.Request) {
	p := s.confirmLiveSource(w, r)
	if p == nil {
		return
	}
	if err := s.Store.SuggestLiveSource(r.Context(), p.Source()); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.adminLive(w, r)
}

func (s *Server) adminLiveRemoveSource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.UnsuggestLiveSource(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	s.adminLive(w, r)
}
