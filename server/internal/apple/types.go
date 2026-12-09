package apple

import (
	"encoding/json"
	"time"
)

// Environment is where a signed record came from.
type Environment string

const (
	Production Environment = "Production"
	Sandbox    Environment = "Sandbox"
	Xcode      Environment = "Xcode" // StoreKit testing in Xcode; never accept in production
)

// AppTransaction proves an install of the app. Every user has one, free or not.
type AppTransaction struct {
	BundleID         string      `json:"bundleId"`
	AppTransactionID string      `json:"appTransactionId"` // stable per Apple Account for this app
	Environment      Environment `json:"receiptType"`      // Apple names it receiptType in app records
	OriginalPurchase Millis      `json:"originalPurchaseDate"`
	Signed           Millis      `json:"signedDate"`
}

// Transaction is one purchase or subscription renewal.
type Transaction struct {
	BundleID              string      `json:"bundleId"`
	Environment           Environment `json:"environment"`
	ProductID             string      `json:"productId"`
	TransactionID         string      `json:"transactionId"`
	OriginalTransactionID string      `json:"originalTransactionId"` // same across renewals
	OriginalPurchase      Millis      `json:"originalPurchaseDate"`
	Expires               Millis      `json:"expiresDate"`
	Revoked               Millis      `json:"revocationDate"` // zero unless refunded
	Signed                Millis      `json:"signedDate"`
}

// Millis is Apple's timestamp: milliseconds since 1970 as a JSON number.
// An absent field leaves it zero; check with IsZero.
type Millis struct{ time.Time }

func (m *Millis) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var ms int64
	if err := json.Unmarshal(b, &ms); err != nil {
		return err
	}
	m.Time = time.UnixMilli(ms)
	return nil
}
