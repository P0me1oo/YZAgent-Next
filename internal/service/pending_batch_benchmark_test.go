package service

import (
	"fmt"
	"testing"

	"github.com/P0me1oo/YZ-Agent/internal/privacy/privacytest"
)

func BenchmarkPendingInflightBatch(b *testing.B) {
	for _, users := range []int{0, 1000, 10000} {
		b.Run(fmt.Sprintf("users-%d", users), func(b *testing.B) {
			dir := b.TempDir()
			privacytest.Bind(b, dir)
			store := newPendingReportStore(pendingTestConfig(dir, 7))
			var batch *pendingBatch
			if users > 0 {
				batch = &pendingBatch{ID: "fixed-batch", pendingTraffic: pendingTraffic{Scoped: true, Direct: make(map[int][2]int64, users)}}
				for id := 1; id <= users; id++ {
					batch.Direct[id] = [2]int64{1024, 2048}
				}
			}
			pending := pendingTraffic{Scoped: true, Direct: map[int][2]int64{1: {1, 1}}}
			if err := store.save(batch, pending); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for sequence := range b.N {
				pending.Direct[1] = [2]int64{int64(sequence + 2), 1}
				if err := store.save(batch, pending); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
