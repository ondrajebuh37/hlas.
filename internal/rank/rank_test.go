package rank

import (
	"testing"
	"time"
)

func TestHotRecencyAndScore(t *testing.T) {
	base := Epoch + 1000000
	if Hot(base+3600, 0) <= Hot(base, 0) {
		t.Fatal("newer post with equal score must rank higher")
	}
	if Hot(base, 10) <= Hot(base, 1) {
		t.Fatal("higher score with equal age must rank higher")
	}
	if Hot(base, -10) >= Hot(base, 0) {
		t.Fatal("negative score must rank lower than zero")
	}
	// score 10 is worth exactly HotHalfLife seconds of recency
	if d := Hot(base, 10) - Hot(base+45000, 0); d > 1e-9 || d < -1e-9 {
		t.Fatalf("score 10 should equal 12.5h of recency, diff %v", d)
	}
}

func TestHotHiddenNewPostNotBuried(t *testing.T) {
	// A post created now with hidden score (effective 0) must outrank a
	// day-old post with a modest public score of +20.
	now := Epoch + 5000000
	if Hot(now, 0) <= Hot(now-86400, 20) {
		t.Fatal("fresh hidden post should not be buried below day-old +20")
	}
}

func TestRawThresholdPhases(t *testing.T) {
	cases := []struct {
		a    Activity
		want int
	}{
		{Activity{PlatformAgeDays: 0, Mean7: 1000}, 5},    // first week fixed
		{Activity{PlatformAgeDays: 6, Mean7: 1000}, 5},    // still first week
		{Activity{PlatformAgeDays: 7, Mean7: 10}, 5},      // 0.2*10=2 -> min 5
		{Activity{PlatformAgeDays: 7, Mean7: 40}, 8},      // 0.2*40=8
		{Activity{PlatformAgeDays: 7, Mean7: 41}, 9},      // ceil(8.2)
		{Activity{PlatformAgeDays: 20, Mean7: 10000}, 50}, // capped
		{Activity{PlatformAgeDays: 30, Mean7: 100, Mean30: 0}, 10},
		{Activity{PlatformAgeDays: 30, Mean7: 60, Mean30: 40}, 10},
		{Activity{PlatformAgeDays: 40, Mean7: -5, Mean30: -5}, 5},
	}
	for i, c := range cases {
		if got := RawThreshold(c.a); got != c.want {
			t.Errorf("case %d: got %d want %d", i, got, c.want)
		}
	}
}

func TestThresholdMonotoneAndBounded(t *testing.T) {
	prev := 0
	for m := 0.0; m < 2000; m += 0.5 {
		v := RawThreshold(Activity{PlatformAgeDays: 10, Mean7: m})
		if v < prev {
			t.Fatalf("not monotone at m=%v", m)
		}
		if v < ThresholdMin || v > ThresholdMax {
			t.Fatalf("out of bounds %d", v)
		}
		prev = v
	}
}

func TestNextThresholdStepLimit(t *testing.T) {
	a := Activity{PlatformAgeDays: 10, Mean7: 1000} // target 50
	got := NextThreshold(5, a)
	if got != 6 {
		t.Fatalf("step from 5 should be limited to 6, got %d", got)
	}
	got = NextThreshold(20, a)
	if got != 24 {
		t.Fatalf("step from 20 should be limited to 24, got %d", got)
	}
	// converges
	v := 5
	for i := 0; i < 60; i++ {
		v = NextThreshold(v, a)
	}
	if v != 50 {
		t.Fatalf("should converge to 50, got %d", v)
	}
	// downward
	if got := NextThreshold(20, Activity{PlatformAgeDays: 10}); got != 16 {
		t.Fatalf("downward step from 20 should be 16, got %d", got)
	}
}

func TestRevealedAndPeriod(t *testing.T) {
	if Revealed(4, 5) || !Revealed(5, 5) {
		t.Fatal("reveal boundary wrong")
	}
	now := time.Unix(Epoch+1e6, 0)
	if v, ok := Period("den", now); !ok || v != now.Unix()-86400 {
		t.Fatal("den")
	}
	if _, ok := Period("rok", now); ok {
		t.Fatal("unknown period accepted")
	}
}
