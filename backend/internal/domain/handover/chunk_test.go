package handover

import "testing"

func TestChunkOf(t *testing.T) {
	for max, want := range map[int]int{0: Chunk, -1: Chunk, 1: 64 << 10, 1 << 20: 1 << 20, MaxChunk: MaxChunk, 1 << 30: MaxChunk} {
		if got := ChunkOf(max); got != want {
			t.Errorf("ChunkOf(%d) = %d, want %d", max, got, want)
		}
	}
}
