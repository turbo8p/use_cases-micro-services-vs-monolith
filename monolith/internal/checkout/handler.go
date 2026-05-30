package checkout

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/checkout", h.checkout)
}

type checkoutReq struct {
	UserID    string `json:"user_id"`
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

type checkoutResp struct {
	OrderID   string  `json:"order_id"`
	PaymentID string  `json:"payment_id"`
	Total     float64 `json:"total"`
	Status    string  `json:"status"`
}

func (h *Handler) checkout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req checkoutReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	result, err := h.svc.Checkout(r.Context(), Request{
		UserID:    req.UserID,
		ProductID: req.ProductID,
		Quantity:  req.Quantity,
	})
	if err != nil {
		msg := err.Error()
		code := http.StatusInternalServerError
		if strings.Contains(msg, "not found") {
			code = http.StatusBadRequest
		} else if strings.Contains(msg, "payment") {
			code = http.StatusPaymentRequired
		}
		if errors.Is(err, r.Context().Err()) {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, msg, code)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(checkoutResp{
		OrderID:   result.OrderID,
		PaymentID: result.PaymentID,
		Total:     result.Total,
		Status:    result.Status,
	})
}
