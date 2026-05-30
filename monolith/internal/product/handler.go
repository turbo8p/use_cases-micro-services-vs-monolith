// HTTP handlers for /products — external client access only.
package product

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type jsonProduct struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

type Handler struct {
	svc *Service
}

func NewHandler(db *sql.DB) *Handler {
	return &Handler{svc: NewService(db)}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/products", h.listProducts)
	mux.HandleFunc("/products/", h.getProduct)
}

func (h *Handler) listProducts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	products, err := h.svc.ListProducts(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := make([]jsonProduct, 0, len(products))
	for _, p := range products {
		out = append(out, jsonProduct{ID: p.ID, Name: p.Name, Price: p.Price, Stock: p.Stock})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (h *Handler) getProduct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/products/")
	if id == "" {
		h.listProducts(w, r)
		return
	}
	p, err := h.svc.GetProduct(r.Context(), id)
	if err == sql.ErrNoRows {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(jsonProduct{ID: p.ID, Name: p.Name, Price: p.Price, Stock: p.Stock})
}
