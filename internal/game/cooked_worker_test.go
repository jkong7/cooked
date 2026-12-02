package game

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jkong7/cooked/internal/ai"
	"github.com/jkong7/cooked/internal/core"
)

type slowOpeningBrain struct {
	fakeBrain
	started chan struct{}
	release chan struct{}
}

func (b *slowOpeningBrain) Argue(ctx context.Context, d ai.Debate, side string) (string, error) {
	if len(d.Turns) == 0 {
		close(b.started)
		select {
		case <-b.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return b.fakeBrain.Argue(ctx, d, side)
}

func TestSlowOpeningBotDoesNotBlockNextBotTurn(t *testing.T) {
	v := setup(t)
	human := v.user(t, "Human")
	ctx := context.Background()
	m, err := v.s.CreateMatch(ctx, core.NewMatch{
		Prompt: "p", A: core.Seat{Bot: true}, B: &core.Seat{UserID: &human.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	brain := &slowOpeningBrain{started: make(chan struct{}), release: make(chan struct{})}
	v.e.Brain = brain
	t.Cleanup(func() {
		close(brain.release)
		waitFor(t, "bot workers to exit", func() bool {
			v.e.mu.Lock()
			defer v.e.mu.Unlock()
			return len(v.e.inflight) == 0
		})
	})

	v.e.kick(m)
	select {
	case <-brain.started:
	case <-time.After(3 * time.Second):
		t.Fatal("bot opening did not start")
	}
	v.now = m.Deadline
	v.e.Tick(ctx)
	if _, err := v.e.Say(ctx, m.Code, human.ID, "my rebuttal"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "bot to post on turn 2 while its opening is still blocked", func() bool {
		got, err := v.s.Match(ctx, m.Code)
		return err == nil && len(got.Turns) == 3 && got.Turns[2].Text == "bot point"
	})
}

type deadlineJudgeBrain struct{ fakeBrain }

func (*deadlineJudgeBrain) Judge(ctx context.Context, _ ai.Debate) (ai.Verdict, error) {
	<-ctx.Done()
	return ai.Verdict{}, ctx.Err()
}

func TestTickFinishesAbandonedJudgingWithLocalFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := setup(t)
		a, b := v.user(t, "A"), v.user(t, "B")
		ctx := context.Background()
		m, err := v.s.CreateMatch(ctx, core.NewMatch{
			Prompt: "p", A: core.Seat{UserID: &a.ID}, B: &core.Seat{UserID: &b.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i := range core.Turns {
			m, err = v.s.Post(ctx, m.Code, core.SideOfTurn(i), i, "point")
			if err != nil {
				t.Fatal(err)
			}
		}
		v.now = m.Deadline
		if ok, err := v.s.BeginJudging(ctx, m.Code); err != nil || !ok {
			t.Fatalf("enter judging = %t, %v", ok, err)
		}

		v.e.Brain = &deadlineJudgeBrain{}
		v.e.Tick(ctx)
		time.Sleep(time.Minute)
		synctest.Wait()
		got, err := v.s.Match(ctx, m.Code)
		if err != nil || got.Status != "done" || got.Winner == "" {
			t.Fatalf("match after a judge timeout = %q, winner %q, error %v", got.Status, got.Winner, err)
		}
	})
}
