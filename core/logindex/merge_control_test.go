// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package logindex

import (
	"math/rand"
	"os"
	"testing"
)

func TestMergeControl(t *testing.T) {
	tmc := &testMergeControl{}
	mc := newMergeControl(threadCount, tmc.getTables, tmc.getMemFileTotal, tmc.getChainRange, tmc.deleteTable, tmc.mergeTable, tmc.requestBlockTable)
}

type testMergeControl struct {
	lock                                           sync.Mutex
	headBlock, tailBlock, finalBlock, memFileTotal uint64
	complete, partial                              tableSet
}

func (tmc *testMergeControl) getTables() (tableSet, tableSet, bool) {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	return tmc.complete, tmc.partial, false
}

func (tmc *testMergeControl) getMemFileTotal() uint64 {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	return tmc.memFileTotal
}

func (tmc *testMergeControl) getChainRange() (uint64, uint64, uint64) {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	return tmc.headBlock, tmc.tailBlock, tmc.finalBlock
}

func (tmc *testMergeControl) deleteTable(id tableID) error {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	t := common.SingleRangeSet[uint64](common.NewRange[uint64](id.index, 1))
	switch {
	case tmc.complete.includes(id):
		tmc.complete[id.level] = tmc.complete[id.level].Difference(t)
	case tmc.partial.includes(id):
		tmc.partial[id.level] = tmc.partial[id.level].Difference(t)
	default:
		return errTableNotFound
	}
	return nil
}

func (tmc *testMergeControl) mergeTable(id tableID, stop func() bool) error {
	tmc.lock.Lock()
	sourceIndices := shiftRangeLevel(common.NewRange[uint64](id.index, 1), ix.params.tableLevels[id.level], ix.params.tableLevels[id.level-1], false)
	for index := range sourceIndices.Iter() {
		if !tmc.complete[id.level-1].Includes(index) {
			return errTableNotFound
		}
	}
	t := common.SingleRangeSet[uint64](common.NewRange[uint64](id.index, 1))
	tmc.partial[id.level] = tmc.partial[id.level].Union(t)
	tmc.lock.Unlock()
	for rand.Intn(100) != 0 {
		if stop() {
			return nil
		}
	}
	tmc.lock.Lock()
	tmc.partial[id.level] = tmc.partial[id.level].Difference(t)
	tmc.complete[id.level] = tmc.complete[id.level].Union(t)
	tmc.lock.Unlock()
	return nil
}

func (tmc *testMergeControl) requestBlockTable(blockNumber uint64) (common.RangeSet[uint64], bool) {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	sent := tmc.expectedBlockTables.Count() < 10
	if sent {
		tmc.expectedBlockTables = tmc.expectedBlockTables.Union(common.SingleRangeSet[uint64](common.NewRange[uint64](blockNumberid.index, 1)))
	}
	return tmc.expectedBlockTables, sent
}
