package benchmarks

import (
	"testing"

	"github.com/BawNer/welsip/benchmarks/frameworks/chiapp"
	"github.com/BawNer/welsip/benchmarks/frameworks/types"
	"github.com/BawNer/welsip/benchmarks/welsipapp"
)

var (
	validTypesInput = types.CreateOrderInput{
		UserID: "usr-42",
		Email:  "buyer@example.com",
		Coupon: "SAVE10",
		Status: "pending",
		Items: []types.OrderItem{
			{SKU: "BOOK-1", Qty: 2, Price: 1500},
			{SKU: "PEN-2", Qty: 3, Price: 200},
		},
	}
	invalidTypesInput = types.CreateOrderInput{
		UserID: "",
		Email:  "bad",
		Coupon: "SAVE10",
		Status: "x",
		Items:  nil,
	}

	validWelsipInput = welsipapp.CreateInput{
		UserID: "usr-42",
		Email:  "buyer@example.com",
		Coupon: "SAVE10",
		Status: "pending",
		Items: []welsipapp.OrderItem{
			{SKU: "BOOK-1", Qty: 2, Price: 1500},
			{SKU: "PEN-2", Qty: 3, Price: 200},
		},
	}
	invalidWelsipInput = welsipapp.CreateInput{
		UserID: "",
		Email:  "bad",
		Coupon: "SAVE10",
		Status: "x",
		Items:  nil,
	}
)

var benchErrSink error

func BenchmarkValidate_Valid(b *testing.B) {
	b.Run("handwritten", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = types.ValidateHandwritten(validTypesInput)
		}
	})
	b.Run("welsip_generated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = welsipapp.ValidateCreate(validWelsipInput)
		}
	})
	b.Run("go_playground_validator", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = chiapp.Validate(validTypesInput)
		}
	})
}

func BenchmarkValidate_Invalid(b *testing.B) {
	b.Run("handwritten", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = types.ValidateHandwritten(invalidTypesInput)
		}
	})
	b.Run("welsip_generated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = welsipapp.ValidateCreate(invalidWelsipInput)
		}
	})
	b.Run("go_playground_validator", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchErrSink = chiapp.Validate(invalidTypesInput)
		}
	})
}
