package protocol

import "time"

// Reservation is a subdomain kept for one account.
type Reservation struct {
	Subdomain string    `json:"subdomain"`
	CreatedAt time.Time `json:"created_at"`
}

// ReservationsResponse is GET /v1/reservations.
type ReservationsResponse struct {
	Reservations []Reservation `json:"reservations"`
	Allowance    int           `json:"allowance"` // how many this account may hold
}

// CreateReservationRequest is POST /v1/reservations. The reply is a Reservation.
type CreateReservationRequest struct {
	Subdomain string `json:"subdomain"`
}
