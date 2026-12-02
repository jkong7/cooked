package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPostRejectsTextAtTurnDeadline(t *testing.T) {
	f := setup(t)
	m := f.live(t, f.user(t, "A"), f.user(t, "B"))
	f.now = m.Deadline

	if _, err := f.s.Post(f.ctx, m.Code, "a", 0, "late"); !errors.Is(err, ErrState) {
		t.Fatalf("late post error = %v, want ErrState", err)
	}
	got, err := f.s.Post(f.ctx, m.Code, "a", 0, "")
	if err != nil || got.Turn != 1 || len(got.Turns) != 1 || got.Turns[0].Text != "" {
		t.Fatalf("timeout could not record the skipped turn: %+v, %v", got, err)
	}
}

func TestVoteDoesNotCommitAfterJudgingStarts(t *testing.T) {
	f := setup(t)
	m := f.playOut(t, f.live(t, f.user(t, "A"), f.user(t, "B")))
	fan := f.user(t, "Fan")
	atClock, resume := make(chan struct{}), make(chan struct{})
	f.s.Now = func() time.Time {
		close(atClock)
		<-resume
		return m.Deadline.Add(-time.Millisecond)
	}
	voted := make(chan error, 1)
	go func() {
		_, err := f.s.Vote(f.ctx, m.Code, fan.ID, "a")
		voted <- err
	}()
	select {
	case <-atClock:
	case <-time.After(3 * time.Second):
		close(resume)
		t.Fatal("vote did not reach the clock")
	}

	// Pause the eligible vote at its timestamp while the judging transition competes with it.
	ctx, cancel := context.WithTimeout(f.ctx, 250*time.Millisecond)
	started, beginErr := f.s.BeginJudging(ctx, m.Code)
	cancel()
	close(resume)
	voteErr := <-voted

	if started && beginErr == nil {
		if !errors.Is(voteErr, ErrState) {
			t.Fatalf("a vote committed after judging started: %v", voteErr)
		}
		return
	}
	if !errors.Is(beginErr, context.DeadlineExceeded) || voteErr != nil {
		t.Fatalf("judging and voting did not serialize: begin=%t, %v, vote=%v", started, beginErr, voteErr)
	}
}

func TestVoteRejectsChangesAtVotingDeadline(t *testing.T) {
	f := setup(t)
	m := f.playOut(t, f.live(t, f.user(t, "A"), f.user(t, "B")))
	fan := f.user(t, "Fan")
	f.now = m.Deadline.Add(-time.Millisecond)
	if _, err := f.s.Vote(f.ctx, m.Code, fan.ID, "a"); err != nil {
		t.Fatal(err)
	}

	f.now = m.Deadline
	if _, err := f.s.Vote(f.ctx, m.Code, fan.ID, "b"); !errors.Is(err, ErrState) {
		t.Fatalf("late vote error = %v, want ErrState", err)
	}
	got, err := f.s.Match(f.ctx, m.Code)
	if err != nil || got.CrowdA != 1 || got.CrowdB != 0 {
		t.Fatalf("late vote changed the tally: %d–%d, %v", got.CrowdA, got.CrowdB, err)
	}
}
