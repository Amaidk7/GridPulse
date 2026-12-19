package inbox

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Claim true deta hai agar ye consumer is event ko PEHLI baar dekh raha hai.
// False ka matlab duplicate hai: kaam dobara mat karo.
// Hamesha usi tx mein call karo jisme projection update hota hai.
func Claim(ctx context.Context, tx pgx.Tx, consumer string, eventID uuid.UUID) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO event_inbox (consumer_name, event_id)
		VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, consumer, eventID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
