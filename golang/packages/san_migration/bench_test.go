package san_migration

import (
	"encoding/binary"
	"math/rand/v2"
	"path/filepath"
	"testing"
	"unsafe"

	bolt "go.etcd.io/bbolt"
)

// Benchmarks against a simple bbolt-backed stack (go.etcd.io/bbolt, here
// only), with real syncs on both: Push (one commit each), Batch (1000
// pushes per commit), Pop, At at random, All.
//
//	go test -run '^$' -bench . -benchmem -benchtime 2s

type benchValue struct {
	A, B int64
	C    float64
}

const benchItems = 100_000

var sinkValue benchValue

func openBench(b *testing.B, mode SyncMode) *Stack[benchValue] {
	s, err := NewStack[benchValue](filepath.Join(b.TempDir(), "st"), StackConfig{Sync: mode})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	return s
}

func fillBench(b *testing.B, s *Stack[benchValue], n int) {
	for i := 0; i < n; i += 10_000 {
		err := s.Batch(func(bt *StackBatch[benchValue]) error {
			for j := i; j < min(n, i+10_000); j++ {
				bt.Push(benchValue{A: int64(j)})
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPush(b *testing.B) {
	for _, mode := range []SyncMode{SyncDurable, SyncFast} {
		b.Run(mode.String(), func(b *testing.B) {
			s := openBench(b, mode)
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				if err := s.Push(benchValue{A: int64(i)}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkBatch1000: one op = one Batch of 1000 pushes (SyncDurable).
func BenchmarkBatch1000(b *testing.B) {
	s := openBench(b, SyncDurable)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		err := s.Batch(func(bt *StackBatch[benchValue]) error {
			for j := range 1000 {
				bt.Push(benchValue{A: int64(i*1000 + j)})
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPop(b *testing.B) {
	for _, mode := range []SyncMode{SyncDurable, SyncFast} {
		b.Run(mode.String(), func(b *testing.B) {
			s := openBench(b, mode)
			fillBench(b, s, benchItems)
			b.ReportAllocs()
			for b.Loop() {
				if s.Len() == 0 {
					b.StopTimer()
					fillBench(b, s, benchItems)
					b.StartTimer()
				}
				v, ok, err := s.Pop()
				if err != nil || !ok {
					b.Fatal(err)
				}
				sinkValue = v
			}
		})
	}
}

func BenchmarkAtRandom(b *testing.B) {
	s := openBench(b, SyncFast)
	fillBench(b, s, benchItems)
	rng := rand.New(rand.NewPCG(1, 2))
	b.ReportAllocs()
	for b.Loop() {
		v, err := s.At(rng.IntN(benchItems))
		if err != nil {
			b.Fatal(err)
		}
		sinkValue = v
	}
}

func BenchmarkViewRandom(b *testing.B) {
	s := openBench(b, SyncFast)
	fillBench(b, s, benchItems)
	rng := rand.New(rand.NewPCG(1, 2))
	b.ReportAllocs()
	var sum int64
	for b.Loop() {
		if err := s.View(rng.IntN(benchItems), func(v *benchValue) { sum += v.A }); err != nil {
			b.Fatal(err)
		}
	}
	sinkValue.A = sum
}

// BenchmarkAll: one op = one item of a 100k-item loop.
func BenchmarkAll(b *testing.B) {
	s := openBench(b, SyncFast)
	fillBench(b, s, benchItems)
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; {
		for _, v := range s.All() {
			sinkValue = v
			if n++; n == b.N {
				break
			}
		}
	}
}

// --- bbolt reference: a stack as one bucket, key = big-endian index.

var bucket = []byte("stack")

type boltStack struct {
	db *bolt.DB
	n  uint64
}

func openBolt(b *testing.B, noSync bool) *boltStack {
	db, err := bolt.Open(filepath.Join(b.TempDir(), "bolt.db"), 0o600, nil)
	if err != nil {
		b.Fatal(err)
	}
	db.NoSync = noSync
	db.Update(func(tx *bolt.Tx) error { _, err := tx.CreateBucketIfNotExists(bucket); return err })
	b.Cleanup(func() { db.Close() })
	return &boltStack{db: db}
}

func boltKey(i uint64) []byte { return binary.BigEndian.AppendUint64(nil, i) }

func valueBytes(v *benchValue) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(v)), unsafe.Sizeof(*v))
}

func (s *boltStack) push(v benchValue) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		err := tx.Bucket(bucket).Put(boltKey(s.n), append([]byte(nil), valueBytes(&v)...))
		if err == nil {
			s.n++
		}
		return err
	})
}

func (s *boltStack) pop() (v benchValue, err error) {
	err = s.db.Update(func(tx *bolt.Tx) error {
		bk := tx.Bucket(bucket)
		k, val := bk.Cursor().Last()
		if k == nil {
			return nil
		}
		copy(valueBytes(&v), val)
		s.n--
		return bk.Delete(k)
	})
	return v, err
}

func (s *boltStack) fill(b *testing.B, n int) {
	for i := 0; i < n; i += 10_000 {
		s.db.Update(func(tx *bolt.Tx) error {
			bk := tx.Bucket(bucket)
			for j := i; j < min(n, i+10_000); j++ {
				v := benchValue{A: int64(j)}
				bk.Put(boltKey(s.n), append([]byte(nil), valueBytes(&v)...))
				s.n++
			}
			return nil
		})
	}
}

func BenchmarkBoltPush(b *testing.B) {
	for _, c := range []struct {
		name   string
		noSync bool
	}{{"sync", false}, {"NoSync", true}} {
		b.Run(c.name, func(b *testing.B) {
			s := openBolt(b, c.noSync)
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				if err := s.push(benchValue{A: int64(i)}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBoltBatch1000(b *testing.B) {
	s := openBolt(b, false)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		s.db.Update(func(tx *bolt.Tx) error {
			bk := tx.Bucket(bucket)
			for j := range 1000 {
				v := benchValue{A: int64(i*1000 + j)}
				if err := bk.Put(boltKey(s.n), append([]byte(nil), valueBytes(&v)...)); err != nil {
					return err
				}
				s.n++
			}
			return nil
		})
	}
}

func BenchmarkBoltPop(b *testing.B) {
	s := openBolt(b, false)
	s.fill(b, benchItems)
	b.ReportAllocs()
	for b.Loop() {
		if s.n == 0 {
			b.StopTimer()
			s.fill(b, benchItems)
			b.StartTimer()
		}
		v, err := s.pop()
		if err != nil {
			b.Fatal(err)
		}
		sinkValue = v
	}
}

func BenchmarkBoltAtRandom(b *testing.B) {
	s := openBolt(b, true)
	s.fill(b, benchItems)
	rng := rand.New(rand.NewPCG(1, 2))
	b.ReportAllocs()
	for b.Loop() {
		s.db.View(func(tx *bolt.Tx) error {
			val := tx.Bucket(bucket).Get(boltKey(uint64(rng.IntN(benchItems))))
			copy(valueBytes(&sinkValue), val)
			return nil
		})
	}
}

// BenchmarkBoltAll: one op = one item of a cursor walk over 100k items.
func BenchmarkBoltAll(b *testing.B) {
	s := openBolt(b, true)
	s.fill(b, benchItems)
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; {
		s.db.View(func(tx *bolt.Tx) error {
			c := tx.Bucket(bucket).Cursor()
			for k, val := c.First(); k != nil; k, val = c.Next() {
				var v benchValue
				copy(valueBytes(&v), val)
				sinkValue = v
				if n++; n == b.N {
					break
				}
			}
			return nil
		})
	}
}
