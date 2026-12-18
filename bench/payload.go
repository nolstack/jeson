// Package bench holds original fixtures for comparing JSON decoders.
package bench

import (
	"encoding/json"
	"fmt"
)

type Address struct {
	Street     string  `json:"street"`
	City       string  `json:"city"`
	Province   string  `json:"province"`
	PostalCode string  `json:"postal_code"`
	Country    string  `json:"country"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
}

type Customer struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Phone    string   `json:"phone"`
	Verified bool     `json:"verified"`
	Nickname *string  `json:"nickname"`
	Address  *Address `json:"address"`
}

type Item struct {
	SKU      string   `json:"sku"`
	Name     string   `json:"name"`
	Qty      int      `json:"qty"`
	Price    float64  `json:"price"`
	Weight   float32  `json:"weight"`
	Tags     []string `json:"tags"`
	Note     *string  `json:"note"`
	Backlog  bool     `json:"backlog"`
	Position uint16   `json:"position"`
}

type Payment struct {
	Method   string  `json:"method"`
	Paid     bool    `json:"paid"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Ref      string  `json:"ref"`
	Attempts uint8   `json:"attempts"`
}

type Order struct {
	ID        string   `json:"id"`
	Number    uint64   `json:"number"`
	Status    string   `json:"status"`
	CreatedAt string   `json:"created_at"`
	Customer  Customer `json:"customer"`
	Items     []Item   `json:"items"`
	Payment   *Payment `json:"payment"`
	Notes     string   `json:"notes"`
	Total     float64  `json:"total"`
	Scores    []int    `json:"scores"`
	Flags     []bool   `json:"flags"`
}

// OrderLite reads a few fields out of an Order document, so most of the input
// has to be skipped.
type OrderLite struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Customer struct {
		Name string `json:"name"`
	} `json:"customer"`
	Items []struct {
		SKU string `json:"sku"`
		Qty int    `json:"qty"`
	} `json:"items"`
	Total float64 `json:"total"`
}

// Untagged relies on case-insensitive key matching.
type Untagged struct {
	Method   string
	Paid     bool
	Amount   float64
	Currency string
	Ref      string
	Attempts uint8
}

type Case struct {
	Name string
	Data []byte
	New  func() any
}

func Cases() []Case {
	medium := mustMarshal(makeOrder(7), false)
	orders := make([]Order, 60)
	for i := range orders {
		orders[i] = makeOrder(i)
	}
	return []Case{
		{"Small", mustMarshal(makeOrder(3).Payment, false), func() any { return new(Payment) }},
		{"SmallUntagged", mustMarshal(makeOrder(3).Payment, false), func() any { return new(Untagged) }},
		{"Medium", medium, func() any { return new(Order) }},
		{"MediumIndent", mustMarshal(makeOrder(7), true), func() any { return new(Order) }},
		{"MediumPartial", medium, func() any { return new(OrderLite) }},
		{"Large", mustMarshal(orders, false), func() any { return new([]Order) }},
		{"LargeSparse", sparse(orders), func() any { return new([]Order) }},
		{"LargeSorted", sorted(orders), func() any { return new([]Order) }},
		{"MediumAny", medium, func() any { return new(any) }},
		{"MediumMap", medium, func() any { return new(map[string]any) }},
		{"LargeAny", mustMarshal(orders, false), func() any { return new(any) }},
		{"StringMap", stringMap(), func() any { return new(map[string]string) }},
		{"IntMap", intMap(), func() any { return new(map[string]int) }},
	}
}

type sparseItem struct {
	SKU      string   `json:"sku"`
	Name     string   `json:"name"`
	Qty      int      `json:"qty"`
	Price    float64  `json:"price"`
	Weight   float32  `json:"weight"`
	Tags     []string `json:"tags,omitempty"`
	Note     *string  `json:"note,omitempty"`
	Backlog  bool     `json:"backlog,omitempty"`
	Position uint16   `json:"position,omitempty"`
}

type sparseCustomer struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Phone    string   `json:"phone"`
	Verified bool     `json:"verified,omitempty"`
	Nickname *string  `json:"nickname,omitempty"`
	Address  *Address `json:"address,omitempty"`
}

type sparseOrder struct {
	ID        string         `json:"id"`
	Number    uint64         `json:"number"`
	Status    string         `json:"status"`
	CreatedAt string         `json:"created_at"`
	Customer  sparseCustomer `json:"customer"`
	Items     []sparseItem   `json:"items"`
	Payment   *Payment       `json:"payment,omitempty"`
	Notes     string         `json:"notes,omitempty"`
	Total     float64        `json:"total"`
	Scores    []int          `json:"scores,omitempty"`
	Flags     []bool         `json:"flags,omitempty"`
}

// sparse re-encodes orders with empty fields omitted, so objects of the same
// type carry different key sets.
func sparse(orders []Order) []byte {
	var out []sparseOrder
	if err := json.Unmarshal(mustMarshal(orders, false), &out); err != nil {
		panic(err)
	}
	return mustMarshal(out, false)
}

// sorted re-encodes orders with keys in alphabetical rather than declaration
// order.
func sorted(orders []Order) []byte {
	var out any
	if err := json.Unmarshal(mustMarshal(orders, false), &out); err != nil {
		panic(err)
	}
	return mustMarshal(out, false)
}

func stringMap() []byte {
	m := map[string]string{}
	for i := range 40 {
		m[fmt.Sprintf("header-key-%02d", i)] = fmt.Sprintf("nilai header nomor %d yang cukup panjang", i)
	}
	return mustMarshal(m, false)
}

func intMap() []byte {
	m := map[string]int{}
	for i := range 40 {
		m[fmt.Sprintf("counter_%02d", i)] = i * 7919
	}
	return mustMarshal(m, false)
}

func mustMarshal(v any, indent bool) []byte {
	var (
		b   []byte
		err error
	)
	if indent {
		b, err = json.MarshalIndent(v, "", "  ")
	} else {
		b, err = json.Marshal(v)
	}
	if err != nil {
		panic(err)
	}
	return b
}

func makeOrder(seed int) Order {
	o := Order{
		ID:        fmt.Sprintf("ord_%08x-4c1d-9e77-b2a0-%012d", seed*7919, seed),
		Number:    uint64(1_000_000_000 + seed*104729),
		Status:    []string{"pending", "paid", "shipped", "delivered", "cancelled"}[seed%5],
		CreatedAt: fmt.Sprintf("2026-%02d-%02dT%02d:15:42+07:00", seed%12+1, seed%28+1, seed%24),
		Customer: Customer{
			ID:       int64(900_000 + seed),
			Name:     fmt.Sprintf("Pelanggan Nomor %d", seed),
			Email:    fmt.Sprintf("pelanggan%d@contoh.example", seed),
			Phone:    fmt.Sprintf("+62812%08d", seed*31337%100_000_000),
			Verified: seed%2 == 0,
			Address: &Address{
				Street:     fmt.Sprintf("Jl. Kaliurang KM %d No. %d", seed%20+1, seed*3+1),
				City:       "Sleman",
				Province:   "Daerah Istimewa Yogyakarta",
				PostalCode: fmt.Sprintf("55%03d", seed%1000),
				Country:    "ID",
				Lat:        -7.7 - float64(seed)/1000,
				Lng:        110.4 + float64(seed)/1000,
			},
		},
		Notes: "Tolong \"jangan\" dibanting.\nTitip ke satpam — terima kasih ☕",
		Total: 0,
		Flags: []bool{seed%2 == 0, seed%3 == 0, true},
	}
	if seed%3 == 0 {
		nick := fmt.Sprintf("plg%d", seed)
		o.Customer.Nickname = &nick
	}
	for i := range seed%4 + 3 {
		it := Item{
			SKU:      fmt.Sprintf("SKU-%05d-%02d", seed*17%100_000, i),
			Name:     fmt.Sprintf("Barang contoh varian %d ukuran sedang", i),
			Qty:      i + 1,
			Price:    float64(12_500*(i+1)) + 0.75,
			Weight:   0.35 * float32(i+1),
			Tags:     []string{"promo", "gudang-jogja", fmt.Sprintf("batch-%d", seed)}[:i%3+1],
			Backlog:  i%4 == 3,
			Position: uint16(i),
		}
		if i%2 == 1 {
			note := "bungkus kado"
			it.Note = &note
		}
		o.Total += it.Price * float64(it.Qty)
		o.Scores = append(o.Scores, seed*i-40)
		o.Items = append(o.Items, it)
	}
	if seed%7 != 6 {
		o.Payment = &Payment{
			Method:   "virtual_account",
			Paid:     seed%2 == 1,
			Amount:   o.Total,
			Currency: "IDR",
			Ref:      fmt.Sprintf("VA-%016d", seed*999_983),
			Attempts: uint8(seed % 4),
		}
	}
	return o
}
