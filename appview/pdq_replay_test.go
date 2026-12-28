package main

import (
	"bytes"
	"context"
	"io"
	"math/bits"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReplayMatchesExactScan(t *testing.T) {
	idx := newReplayIndex()
	rng := rand.New(rand.NewSource(42))
	// The distributed 64-bit boundary needs the extra four-bit probe.
	zero := make([]byte, 32)
	even := bytes.Repeat([]byte{0x0f, 0}, 16)
	idx.add(1, zero)
	if id, d := idx.match(2, even); id != 1 || d != 64 {
		t.Fatal(id, d)
	}
	even[31] = 1
	if id, d := idx.match(3, even); id != 3 || d != 0 {
		t.Fatal(id, d)
	}
	for pos := int32(4); pos < 504; pos++ {
		data := make([]byte, 32)
		rng.Read(data)
		if pos%2 == 0 {
			for i := range data {
				data[i] &= 0x33
			}
		}
		want, dist := pos, 65
		for _, anchor := range idx.anchors {
			total := 0
			for i, v := range packedPDQ(data) {
				total += bits.OnesCount64(v ^ anchor.hash[i])
			}
			if total < dist {
				want, dist = anchor.pos, total
			}
		}
		if want == pos {
			dist = 0
		}
		if id, d := idx.match(pos, data); id != want || d != dist {
			t.Fatalf("position %d: got %d/%d, expected %d/%d", pos, id, d, want, dist)
		}
	}
}

func TestReplayRestoresOnlyActiveAnchors(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	schema, err := os.ReadFile("../experiments/pdq/replay.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, pdqSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, "DROP SCHEMA pdq_replay CASCADE")
	if _, err = conn.Exec(ctx, `
		INSERT INTO pdq_replay.files(pos,cid) VALUES (1,'a'),(2,'b'),(3,'c'),(4,'d'),(5,'missing');
		INSERT INTO pdq_replay.results(pos,bits,quality,anchor,distance) VALUES
		(1,0::bit(256),100,1,0),(2,1::bit(256),100,1,1),(3,2::bit(256),0,3,0);
		INSERT INTO pdq_replay.results(pos,failure) VALUES(4,'removed')`); err != nil {
		t.Fatal(err)
	}
	idx, after, err := restoreReplay(ctx, conn.Conn())
	if err != nil || after != 4 || len(idx.anchors) != 1 {
		t.Fatal(after, err)
	}
	batch, err := replayBatch(ctx, conn.Conn(), after, 5)
	if err != nil || len(batch) != 1 || batch[0].Pos != 5 || len(batch[0].Sources) != 0 {
		t.Fatal(batch, err)
	}
	if _, err = conn.Exec(ctx, "DELETE FROM pdq_replay.results WHERE pos=2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = restoreReplay(ctx, conn.Conn()); err == nil {
		t.Fatal("accepted a gap")
	}
}

func TestReplayClosestThenOldest(t *testing.T) {
	idx := newReplayIndex()
	idx.add(1, testPDQ(t, 0).bits.Bytes)
	idx.add(2, testPDQ(t, 100).bits.Bytes)
	if id, d := idx.match(3, testPDQ(t, 60).bits.Bytes); id != 2 || d != 40 {
		t.Fatalf("closer anchor lost: %d / %d", id, d)
	}
	if id, d := idx.match(4, testPDQ(t, 50).bits.Bytes); id != 1 || d != 50 {
		t.Fatalf("oldest anchor lost tie: %d / %d", id, d)
	}
}

func BenchmarkReplayMillion(b *testing.B) {
	idx := newReplayIndex()
	rng := rand.New(rand.NewSource(42))
	data := make([]byte, 32)
	for pos := int32(1); pos <= 1000000; pos++ {
		rng.Read(data)
		idx.add(pos, data)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rng.Read(data)
		idx.match(1000001+int32(i), data)
	}
}

func TestReplayFingerprintRetry(t *testing.T) {
	for _, status := range []int{503, 422} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(r.Body)
			if err != nil || string(data) != "original" {
				t.Error("retry lost the original bytes")
			}
			if calls.Add(1) == 1 {
				w.WriteHeader(status)
				return
			}
			io.WriteString(w, `{"hash":"`+strings.Repeat("cd", 32)+`","quality":90}`)
		}))
		fp, err := replayFingerprint(context.Background(), srv.URL, []byte("original"))
		srv.Close()
		if status == 503 && (err != nil || !fp.bits.Valid || calls.Load() != 2) {
			t.Fatalf("transient error: %v, calls %d", err, calls.Load())
		}
		if status == 422 && (err == nil || calls.Load() != 1) {
			t.Fatalf("decode error: %v, calls %d", err, calls.Load())
		}
	}
}
