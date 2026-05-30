// HTTP handlers for the /users/* routes — exposed to external clients only.
// Internal code must use domain.UserService, not this handler.
package user

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

// jsonUser is the external API representation (separate from domain.User to allow
// independent evolution of the HTTP contract vs the internal model).
type jsonUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Handler struct {
	svc *Service
}

func NewHandler(db *sql.DB) *Handler {
	return &Handler{svc: NewService(db)}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/users/", h.getUser)
}

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/users/")
	if id == "" {
		http.Error(w, "missing user id", http.StatusBadRequest)
		return
	}
	u, err := h.svc.GetUser(r.Context(), id)
	if err == sql.ErrNoRows {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(jsonUser{ID: u.ID, Name: u.Name, Email: u.Email})
}
