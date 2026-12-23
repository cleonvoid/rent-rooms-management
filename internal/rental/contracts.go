package rental

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
)

// Setup is the landlord's first setup (FR-1). DepositMode is "app" or "notebook".
type Setup struct {
	FirstPeriod time.Time
	DepositMode string
}

// SaveSetup creates or changes the setup; SetupFixed once any contract exists.
func SaveSetup(ctx context.Context, tx pgx.Tx, s Setup) error { return ErrNotImplemented }

// LoadSetup returns the setup and whether it exists.
func LoadSetup(ctx context.Context, tx pgx.Tx) (Setup, bool, error) {
	return Setup{}, false, ErrNotImplemented
}

// NeededReadings lists the meter kinds ("electricity", "water") whose rule for the room is metered in the contract's first app
// month: the first period for a move-in before it, else the move-in month (FR-6).
func NeededReadings(ctx context.Context, tx pgx.Tx, roomID string, moveIn time.Time) ([]string, error) {
	return nil, ErrNotImplemented
}

// NewTenant is a tenant typed on a form. IDNumber is as typed; it is normalized and sealed.
type NewTenant struct {
	FullName, Phone, IDNumber string
}

// Occupant is a tenant in a contract: an existing TenantID, or New.
type Occupant struct {
	TenantID       string
	New            NewTenant
	Representative bool
}

// Facts are the dated EVN facts (FR-9). A nil pointer, an empty Category or a zero LeaseEnd is "not known yet".
type Facts struct {
	Category       billing.Category
	FullyDeclared  *bool
	DeclaredPeople *int64
	DirectSupplier *bool
	LeaseEnd       time.Time
}

// NewContract is the New contract form (FR-2). Opening is required for an existing contract in app mode (0 confirms zero) and
// refused otherwise; Deposit > 0 is a received entry on the move-in day.
type NewContract struct {
	RequestID, RoomID string
	MoveIn            time.Time
	Rent, Vehicles    int64
	Tenants           []Occupant
	Facts             Facts
	Readings          map[string]int64
	Opening           *int64
	Deposit           int64
}

// CreateContract stores a contract with its first rows, meters, start readings and deposit. The same RequestID with the same
// content returns the first contract's id; with other content, RequestReused.
func CreateContract(ctx context.Context, tx pgx.Tx, key Key, c NewContract) (string, error) {
	return "", ErrNotImplemented
}

// ChangeRent starts a new rent on the first day of a month (Q-28).
func ChangeRent(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, rent int64) error {
	return ErrNotImplemented
}

// ChangeVehicles starts a new vehicle count on any date.
func ChangeVehicles(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, n int64) error {
	return ErrNotImplemented
}

// ChangeFacts starts new EVN facts on any date.
func ChangeFacts(ctx context.Context, tx pgx.Tx, contractID string, from time.Time, f Facts) error {
	return ErrNotImplemented
}

// AddOccupant adds a tenant from a date and returns the occupant row's id.
func AddOccupant(ctx context.Context, tx pgx.Tx, key Key, contractID string, from time.Time, o Occupant) (string, error) {
	return "", ErrNotImplemented
}

// EndOccupant ends a tenant's stay on a date. When the representative leaves, nextRep names the tenant who takes over.
func EndOccupant(ctx context.Context, tx pgx.Tx, contractID, occupantID string, on time.Time, nextRep string) error {
	return ErrNotImplemented
}

// ChangeRepresentative makes a present tenant the representative from a date.
func ChangeRepresentative(ctx context.Context, tx pgx.Tx, contractID, tenantID string, from time.Time) error {
	return ErrNotImplemented
}

// UpdateTenant changes a tenant's details. An empty IDNumber keeps the stored one unless clearID.
func UpdateTenant(ctx context.Context, tx pgx.Tx, key Key, tenantID string, t NewTenant, clearID bool) error {
	return ErrNotImplemented
}

// DeleteTenant deletes a tenant who is in no contract.
func DeleteTenant(ctx context.Context, tx pgx.Tx, tenantID string) error { return ErrNotImplemented }

// TenantIDNumber opens a tenant's ID number; "" when none is stored.
func TenantIDNumber(ctx context.Context, tx pgx.Tx, key Key, tenantID string) (string, error) {
	return "", ErrNotImplemented
}
