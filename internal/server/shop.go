package server

import (
	"net/http"
	"strconv"
)

// Shop endpoints. Every call acts as the logged-in player: you see offers
// made for you and by you, buy only what was made for you, and delete only
// what you listed.

func offerID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "invalid offer id")
		return 0, false
	}
	return id, true
}

func (s *Server) handleGetShop(w http.ResponseWriter, r *http.Request) {
	shop, err := s.store.GetShop(r.Context(), currentUser(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, shop)
}

func (s *Server) handleCreateOffer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RecipientID int    `json:"recipientId"`
		Title       string `json:"title"`
		Price       int    `json:"price"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	offer, err := s.store.CreateOffer(r.Context(), currentUser(r).ID, in.RecipientID, in.Title, in.Price)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusCreated, offer)
}

func (s *Server) handleBuyOffer(w http.ResponseWriter, r *http.Request) {
	id, ok := offerID(w, r)
	if !ok {
		return
	}
	offer, wallet, err := s.store.BuyOffer(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"offer": offer, "wallet": wallet})
}

func (s *Server) handleDeleteOffer(w http.ResponseWriter, r *http.Request) {
	id, ok := offerID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteOffer(r.Context(), currentUser(r).ID, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
