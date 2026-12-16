package types

import (
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"
)

type OrderItem struct {
	SKU   string `json:"sku"`
	Qty   int    `json:"qty"`
	Price int64  `json:"price"`
}

type Order struct {
	ID     string      `json:"id"`
	UserID string      `json:"user_id"`
	Email  string      `json:"email"`
	Coupon string      `json:"coupon"`
	Status string      `json:"status"`
	Items  []OrderItem `json:"items"`
	Total  int64       `json:"total"`
}

type CreateOrderInput struct {
	UserID string      `json:"user_id" validate:"required,min=3,max=64" binding:"required,min=3,max=64"`
	Email  string      `json:"email"   validate:"required,email"      binding:"required,email"`
	Coupon string      `json:"coupon"  validate:"max=32"              binding:"max=32"`
	Status string      `json:"status"  validate:"required,min=2,max=20" binding:"required,min=2,max=20"`
	Items  []OrderItem `json:"items"   validate:"required,min=1"      binding:"required,min=1"`
}

type CreateOrderOutput struct {
	OrderID string `json:"order_id"`
	Total   int64  `json:"total"`
	Status  string `json:"status"`
}

type GetOrderOutput struct {
	Order *Order `json:"order"`
}

type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func ComputeCreateOrder(in CreateOrderInput) CreateOrderOutput {
	var total int64
	for _, item := range in.Items {
		total += item.Price * int64(item.Qty)
	}
	return CreateOrderOutput{
		OrderID: "ord-1",
		Total:   total,
		Status:  in.Status,
	}
}

func GetOrderByID(id string) GetOrderOutput {
	return GetOrderOutput{
		Order: &Order{
			ID:     id,
			UserID: "usr-42",
			Email:  "buyer@example.com",
			Coupon: "SAVE10",
			Status: "pending",
			Items: []OrderItem{
				{SKU: "BOOK-1", Qty: 2, Price: 1500},
			},
			Total: 3000,
		},
	}
}

// ValidateHandwritten validates CreateOrderInput without reflection, matching the contract rules.
func ValidateHandwritten(in CreateOrderInput) error {
	userID := strings.TrimSpace(in.UserID)
	if userID == "" {
		return errors.New("user_id is required")
	}
	if n := utf8.RuneCountInString(userID); n < 3 || n > 64 {
		return errors.New("user_id length must be between 3 and 64")
	}
	email := strings.TrimSpace(in.Email)
	if email == "" || !isValidEmail(email) {
		return errors.New("email must be a valid email address")
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Coupon)) > 32 {
		return errors.New("coupon length must be at most 32")
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		return errors.New("status is required")
	}
	if n := utf8.RuneCountInString(status); n < 2 || n > 20 {
		return errors.New("status length must be between 2 and 20")
	}
	if len(in.Items) < 1 {
		return errors.New("items must contain at least 1 item(s)")
	}
	return nil
}

func isValidEmail(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndexByte(addr.Address, '@')
	if at <= 0 || at >= len(addr.Address)-1 {
		return false
	}
	domain := addr.Address[at+1:]
	dot := strings.IndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1 && !strings.HasSuffix(domain, ".")
}
