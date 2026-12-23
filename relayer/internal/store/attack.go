package store

import "context"

// ForgedHeader is the header the attack demonstration submitted.
type ForgedHeader struct {
	PendingID Hash
	Height    uint64
	Tx        Hash
}

// PollAttack reports the attacker's service as alive, with whether it holds a bond to lose,
// and claims a visitor's waiting request if it does: its ID, or false. A claimed request is
// never handed out again.
func (w Writer) PollAttack(ctx context.Context, attacker []byte, ready bool) (int64, bool, error) {
	var id *int64
	if err := w.q.QueryRow(ctx, "select tessera_api.poll_attack($1, $2)", attacker, ready).Scan(&id); err != nil {
		return 0, false, mapErr("poll attack requests", err)
	}
	if id == nil {
		return 0, false, nil
	}
	return *id, true, nil
}

// FinishAttack records what a claimed request led to; nil means nothing was submitted.
func (w Writer) FinishAttack(ctx context.Context, id int64, h *ForgedHeader) error {
	var pending, tx []byte
	var height *uint64
	if h != nil {
		pending, tx, height = h.PendingID[:], h.Tx[:], &h.Height
	}
	_, err := w.q.Exec(ctx, "select tessera_api.finish_attack($1, $2, $3, $4)", id, pending, height, tx)
	return mapErr("record attack", err)
}
