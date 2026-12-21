package relayer

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/tessera-bridge/tessera/internal/chain"
	"github.com/tessera-bridge/tessera/internal/supabase"
)

// ChallengeRecord tracks a pending submission that the challenger is watching.
// Env carries the full message envelope so VerifySubmission can re-derive the
// proof's embedded msgID identically to the submitting relayer (a mismatch in
// SourceApp/Nonce here would cause an honest re-derivation to look like fraud).
type ChallengeRecord struct {
	SubmissionID   string
	SubmissionDBID int64
	SubmitterAddr  string
	ClaimedRoot    [32]byte
	SourceChainID  string
	BlockHeight    uint64
	Nonce          uint64
	Deadline       time.Time
	Env            chain.MessageEnvelope
}

// runChallenger monitors submitted messages and:
//  1. Challenges any whose transformed root does not match the independently recomputed root (S-2).
//  2. Claims absence slash when the challenge window expires without execution (S-3).
func (r *Runner) runChallenger(ctx context.Context) {
	slog.Info("challenger goroutine started")
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("challenger goroutine exiting")
			return
		case <-ticker.C:
			r.scanForChallenges(ctx)
		}
	}
}

// scanForChallenges iterates all pending submissions and:
//   - Independently re-derives the transformed root.
//   - If the re-derived root differs, files an on-chain challenge (S-2).
//   - If the submission is past deadline with no execution recorded, claims absence slash (S-3).
func (r *Runner) scanForChallenges(ctx context.Context) {
	for _, ps := range r.pendingList() {
		// Re-verify the submitted proof.
		var claimedRoot [32]byte
		copy(claimedRoot[:], ps.Proof.StateRoot) // safe: copy handles short slices
		rec := ChallengeRecord{
			SubmissionID:   hex.EncodeToString(ps.SubmissionID[:]),
			SubmissionDBID: ps.SubmissionDBID,
			SubmitterAddr:  r.cfg.RelayerAddr,
			ClaimedRoot:    claimedRoot,
			SourceChainID:  ps.SourceChainID,
			BlockHeight:    ps.BlockHeight,
			Nonce:          ps.Nonce,
			Deadline:       ps.Deadline,
			Env:            ps.Env,
		}

		matches, ourRoot, err := r.VerifySubmission(ctx, rec)
		if err != nil {
			slog.Error("challenger: VerifySubmission failed",
				"submission_id", rec.SubmissionID, "err", err)
			continue
		}

		if !matches {
			// S-2: fraud detected — file on-chain challenge.
			r.handleFraud(ctx, ps, ourRoot)
			continue
		}

		// S-4: force-frivolous fault — file a baseless challenge against an honest submission.
		if r.IsForceFrivolous() {
			var fakeWrongRoot [32]byte
			for i := range fakeWrongRoot {
				fakeWrongRoot[i] = byte(i + 1) // deterministic garbage root
			}
			slog.Warn("challenger: FORCE FRIVOLOUS active — filing baseless challenge (S-4 scenario)",
				"submission_id", rec.SubmissionID, "nonce", ps.Nonce)
			r.handleFraud(ctx, ps, fakeWrongRoot)
			continue
		}

		// S-3: check absence — if past deadline + still in pending (not executed by us),
		// claim absence slash so the submission is removed and the original submitter slashed.
		// NOTE: In the honest-path (S-1), scheduleExecuteMessage removes the entry before
		// this deadline check fires. Only truly absent submissions reach here.
		if time.Now().After(ps.Deadline.Add(30 * time.Second)) {
			r.handleAbsence(ctx, ps)
		}
	}
}

// handleFraud files an on-chain challenge for a fraudulent submission (S-2).
func (r *Runner) handleFraud(ctx context.Context, ps *pendingSubmission, ourRoot [32]byte) {
	slog.Warn("FRAUD DETECTED: filing on-chain challenge",
		"submission_id", hex.EncodeToString(ps.SubmissionID[:]),
		"claimed_root", hex.EncodeToString(ps.Proof.StateRoot),
		"our_root", hex.EncodeToString(ourRoot[:]),
		"nonce", ps.Nonce)

	// Build counter-proof using our independently computed root.
	counterProof := ps.Proof
	counterProof.StateRoot = ourRoot[:]

	txHash, err := ps.DestPlugin.SubmitChallenge(ctx, ps.SubmissionID, counterProof)
	if err != nil {
		slog.Error("handleFraud: SubmitChallenge failed",
			"submission_id", hex.EncodeToString(ps.SubmissionID[:]), "err", err)
		return
	}

	slog.Info("handleFraud: challenge filed",
		"tx_hash", txHash,
		"submission_id", hex.EncodeToString(ps.SubmissionID[:]))

	r.removePending(ps.SubmissionID)
	r.dbUpdateSubmissionStatus(ctx, ps.SubmissionDBID, "challenged", txHash)
	r.dbUpdateMessageStatus(ctx, ps.MessageDBID, "challenged")

	// P-10.8: emit Challenged + Slashed (or ChallengeRejected for S-4) into
	// the events table so the demo log can show the dispute pipeline.
	destChain := ps.DestPlugin.ChainID()
	frivolous := r.IsForceFrivolous()
	r.dbAppendPipelineEvent(ctx, destChain, 0, txHash,
		"Challenged", ps.Env.DestApp, map[string]any{
			"nonce":        ps.Nonce,
			"relayer":      r.cfg.RelayerAddr,
			"wrong_root":   hex.EncodeToString(ps.Proof.StateRoot),
			"correct_root": hex.EncodeToString(ourRoot[:]),
			"result":       map[bool]string{true: "baseless", false: "fraud"}[frivolous],
		})
	if frivolous {
		// Frivolous challenger forfeits 25% of their bond.
		r.dbAppendPipelineEvent(ctx, destChain, 0, txHash,
			"ChallengeRejected", ps.Env.DestApp, map[string]any{
				"nonce":          ps.Nonce,
				"relayer":        r.cfg.RelayerAddr,
				"slash_pct":      25,
				"amount_slashed": "0.005",
				"paid_to":        "submitter",
			})
	} else {
		// Lying submitter loses 50% of bond, paid to the challenger.
		// P-10.11: `relayer` is the slashed party — the relayer EOA that
		// submitted the bad fingerprint. In the single-node self-test path
		// (the demo) this is the local relayer, which also collected the
		// slash. Previously this was `ps.Env.SourceApp`, the source-app
		// *contract* address (BridgeVault / bridge-mint), which made the
		// demo log claim a contract was slashed. Multi-node attribution
		// would require reading the Submitted event's submitter field on
		// the destination chain — out of scope while both roles share one
		// node.
		r.dbAppendPipelineEvent(ctx, destChain, 0, txHash,
			"Slashed", ps.Env.DestApp, map[string]any{
				"nonce":          ps.Nonce,
				"relayer":        r.cfg.RelayerAddr,
				"slash_pct":      50,
				"reason":         "wrong fingerprint",
				"amount_slashed": "0.01",
				"paid_to":        r.cfg.RelayerAddr,
			})
	}

	// Record dispute in DB.
	if r.cfg.DB != nil && ps.SubmissionDBID != 0 {
		disputeID, err := r.cfg.DB.InsertDispute(ctx, supabase.DisputeRow{
			SubmissionID:       ps.SubmissionDBID,
			ChallengerAddress:  r.cfg.RelayerAddr,
			CorrectFingerprint: hex.EncodeToString(ourRoot[:]),
			DisputeTxHash:      txHash,
			Outcome:            "pending",
		})
		if err != nil {
			slog.Error("db InsertDispute failed", "err", err)
			return
		}
		slog.Debug("db: dispute recorded", "dispute_id", disputeID)
	}
}

// handleAbsence claims an absence slash when the assigned submitter did not act (S-3).
func (r *Runner) handleAbsence(ctx context.Context, ps *pendingSubmission) {
	slog.Warn("absence detected: claiming slash",
		"submission_id", hex.EncodeToString(ps.SubmissionID[:]),
		"nonce", ps.Nonce,
		"deadline_expired", time.Now().After(ps.Deadline))

	txHash, err := ps.DestPlugin.ClaimAbsenceSlash(ctx, ps.SubmissionID)
	if err != nil {
		slog.Error("handleAbsence: ClaimAbsenceSlash failed",
			"submission_id", hex.EncodeToString(ps.SubmissionID[:]), "err", err)
		return
	}

	slog.Info("handleAbsence: absence slash claimed",
		"tx_hash", txHash,
		"submission_id", hex.EncodeToString(ps.SubmissionID[:]))

	r.removePending(ps.SubmissionID)
	r.dbUpdateSubmissionStatus(ctx, ps.SubmissionDBID, "slashed", txHash)
	r.dbUpdateMessageStatus(ctx, ps.MessageDBID, "reverted")

	// P-10.8: emit AbsenceSlash for the demo log so the silent scenario
	// shows the handover + slash on screen.
	// P-10.11: `relayer` is the slashed (absent) submitter EOA, not the
	// source-app contract. See the corresponding fix in handleFraud above.
	r.dbAppendPipelineEvent(ctx, ps.DestPlugin.ChainID(), 0, txHash,
		"AbsenceSlash", ps.Env.DestApp, map[string]any{
			"nonce":          ps.Nonce,
			"relayer":        r.cfg.RelayerAddr,
			"slash_pct":      50,
			"reason":         "absence",
			"amount_slashed": "0.01",
			"paid_to":        r.cfg.RelayerAddr,
		})
}

// VerifySubmission independently verifies a submission's transformed root (R-52).
// Returns (true, ourRoot, nil) if our computed root matches the claimed root.
// Returns (false, ourRoot, nil) if a mismatch is detected — caller should file dispute.
func (r *Runner) VerifySubmission(ctx context.Context, rec ChallengeRecord) (bool, [32]byte, error) {
	src, dst := r.pluginForChain(rec.SourceChainID)
	if src == nil {
		return false, [32]byte{}, errUnknownChain(rec.SourceChainID)
	}

	ev := chain.Event{
		SourceChainID: rec.SourceChainID,
		BlockHeight:   rec.BlockHeight,
		Nonce:         rec.Nonce,
	}
	proof, err := src.FetchProof(ctx, ev, rec.BlockHeight)
	if err != nil {
		return false, [32]byte{}, fmt.Errorf("VerifySubmission FetchProof: %w", err)
	}

	// Pass the full envelope through so PatriciaToIAVL/IAVLToPatricia
	// embed the same msgID the submitter used. If rec.Env is the zero
	// value (legacy callers that haven't been updated), fall back to
	// dst.ChainID() — the proof will fail msgID equality on the contract,
	// but our local re-derivation will at least show the divergence.
	envForTransform := rec.Env
	if envForTransform.SourceChainID == "" {
		envForTransform.SourceChainID = rec.SourceChainID
	}
	if envForTransform.DestChainID == "" && dst != nil {
		envForTransform.DestChainID = dst.ChainID()
	}
	transformed, err := src.TranslateProofTo(proof, envForTransform)
	if err != nil {
		return false, [32]byte{}, fmt.Errorf("VerifySubmission TranslateProofTo: %w", err)
	}

	var ourRoot [32]byte
	copy(ourRoot[:], transformed.StateRoot)
	matches := ourRoot == rec.ClaimedRoot

	if !matches {
		slog.Warn("FRAUD DETECTED: submitted root differs from independently computed root",
			"submission_id", rec.SubmissionID,
			"claimed_root", fmt.Sprintf("%x", rec.ClaimedRoot),
			"our_root", fmt.Sprintf("%x", ourRoot),
			"source", rec.SourceChainID,
			"height", rec.BlockHeight,
			"nonce", rec.Nonce)
	}
	return matches, ourRoot, nil
}
