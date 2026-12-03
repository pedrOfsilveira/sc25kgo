package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

// maxBody limits JSON request bodies; every request we accept is tiny.
const maxBody = 4 << 10

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func respondError(w http.ResponseWriter, status int, msg string) {
	respondJSON(w, status, map[string]string{"error": msg})
}

// fail maps store errors to HTTP status codes and hides internal details.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ve *store.ValidationError
	switch {
	case errors.As(err, &ve):
		respondError(w, http.StatusBadRequest, ve.Msg)
	case errors.Is(err, store.ErrNotFound):
		respondError(w, http.StatusNotFound, "not found")
	default:
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		respondError(w, http.StatusInternalServerError, "internal error")
	}
}

// decodeJSON reads exactly one JSON object with no unknown fields.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		respondError(w, http.StatusBadRequest, "body must contain a single JSON object")
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		s.log.Error("health check failed", "err", err)
		respondJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "database": "unreachable"})
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "ok"})
}

func (s *Server) handleListStages(w http.ResponseWriter, r *http.Request) {
	stages, err := s.store.ListStages(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, stages)
}

func (s *Server) handleGetStage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "invalid stage id")
		return
	}
	stage, err := s.store.GetStage(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, stage)
}

func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProgress(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, p)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			respondError(w, http.StatusBadRequest, "limit must be between 1 and 500")
			return
		}
		limit = n
	}
	runs, err := s.store.ListRuns(r.Context(), currentUser(r).ID, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, runs)
}

func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	var in store.RunInput
	if !decodeJSON(w, r, &in) {
		return
	}
	userID := currentUser(r).ID
	before := s.badgesOrNil(r, userID)
	run, err := s.store.RecordRun(r.Context(), userID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	profile, err := s.store.GetProfile(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusCreated, map[string]any{
		"run":       run,
		"profile":   profile,
		"newBadges": s.newBadges(r, userID, before),
	})
}

func (s *Server) handleBadges(w http.ResponseWriter, r *http.Request) {
	badges, err := s.store.Badges(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, badges)
}

// badgesOrNil snapshots badges before a change. Badges are a bonus: if they
// can't be computed the request still succeeds, just without "newBadges".
func (s *Server) badgesOrNil(r *http.Request, userID int) []store.Badge {
	b, err := s.store.Badges(r.Context(), userID)
	if err != nil {
		s.log.Error("compute badges", "err", err)
		return nil
	}
	return b
}

// newBadges returns the ids unlocked since the before snapshot.
func (s *Server) newBadges(r *http.Request, userID int, before []store.Badge) []string {
	if before == nil {
		return []string{}
	}
	after := s.badgesOrNil(r, userID)
	if after == nil {
		return []string{}
	}
	return store.NewlyUnlocked(before, after)
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, currentUser(r))
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	var patch store.ProfilePatch
	if !decodeJSON(w, r, &patch) {
		return
	}
	p, err := s.store.UpdateProfile(r.Context(), currentUser(r).ID, patch)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, p)
}
