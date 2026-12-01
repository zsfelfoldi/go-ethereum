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
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

var testParams = &Params{
	tableLevels: []uint64{0x1, 0x10, 0x100, 0x1000},
}

type testMergeControl struct {
	params                                         *Params
	mc                                             *mergeControl
	regTokenCh                                     chan chan struct{}
	lock                                           sync.Mutex
	headBlock, tailBlock, finalBlock, memFileTotal uint64
	complete, partial                              tableSet
	blockTableReqCh                                chan uint64
	expectedBlockTables                            common.RangeSet[uint64]
}

func TestMergeControl(t *testing.T) {
	threadCount := 4
	tmc := &testMergeControl{
		params:          testParams,
		complete:        testParams.newTableSet(),
		partial:         testParams.newTableSet(),
		regTokenCh:      make(chan chan struct{}, threadCount+1),
		blockTableReqCh: make(chan uint64, 8),
		headBlock:       1000,
		finalBlock:      900,
	}
	go tmc.tokenLoop()
	defer close(tmc.regTokenCh)
	go tmc.blockTableLoop()
	defer close(tmc.blockTableReqCh)
	//tmc.mc = newMergeControl(testParams, threadCount, tmc.getTables, tmc.getMemFileTotal, tmc.getChainRange, tmc.createTable, tmc.deleteTable, tmc.mergeTable, tmc.requestBlockTable)
	tmc.mc.testFinishedHook = make(chan struct{})
	tmc.mc.start()
	tmc.mc.trigger()
	<-tmc.mc.testFinishedHook
	fmt.Println("*** finished")
	exp := tmc.mc.makeTargetSet(tmc.complete)
	tmc.lock.Lock()
	defer tmc.lock.Unlock()
	if !tmc.complete.equals(exp) {
		t.Fatalf("Incorrect final table set (expected %v, got %v)", exp, tmc.complete)
	}
	if tmc.partial.count() != 0 {
		t.Fatalf("Unexpected partial tables in final state: %v", tmc.partial)
	}
}

func (tmc *testMergeControl) tokenLoop() {
	var tokenCh []chan struct{}
	for {
		var (
			readIndex int
			readCh    chan struct{}
		)
		if len(tokenCh) > 0 {
			readIndex = rand.Intn(len(tokenCh))
			readCh = tokenCh[readIndex]
		}
		select {
		case ch, ok := <-tmc.regTokenCh:
			if !ok {
				return
			}
			tokenCh = append(tokenCh, ch)
			fmt.Println("+++", len(tokenCh))
		case _, ok := <-readCh:
			if !ok {
				tokenCh[readIndex] = tokenCh[len(tokenCh)-1]
				tokenCh = tokenCh[:len(tokenCh)-1]
				fmt.Println("---", len(tokenCh))
			}
		}
	}
}

func (tmc *testMergeControl) blockTableLoop() {
	for number := range tmc.blockTableReqCh {
		tmc.lock.Lock()
		t := common.SingleRangeSet[uint64](common.NewRange[uint64](number, 1))
		tmc.partial[0] = tmc.partial[0].Union(t)
		fmt.Println("t0", tmc.complete, tmc.partial)
		tmc.lock.Unlock()
		tokenCh := make(chan struct{}, 1)
		tmc.regTokenCh <- tokenCh
		tokenCh <- struct{}{}
		close(tokenCh)
		tmc.lock.Lock()
		tmc.partial[0] = tmc.partial[0].Difference(t)
		tmc.complete[0] = tmc.complete[0].Union(t)
		fmt.Println("t1", tmc.complete, tmc.partial)
		tmc.lock.Unlock()
		tmc.mc.trigger()
	}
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
	fmt.Println("t4", tmc.complete, tmc.partial)
	return nil
}

func (tmc *testMergeControl) mergeTable(id tableID, stop func() bool) error {
	tmc.lock.Lock()
	sourceIndices := shiftRangeLevel(common.NewRange[uint64](id.index, 1), tmc.params.tableLevels[id.level], tmc.params.tableLevels[id.level-1], false)
	for index := range sourceIndices.Iter() {
		if !tmc.complete[id.level-1].Includes(index) {
			return errTableNotFound
		}
	}
	t := common.SingleRangeSet[uint64](common.NewRange[uint64](id.index, 1))
	tmc.partial[id.level] = tmc.partial[id.level].Union(t)
	fmt.Println("t2", tmc.complete, tmc.partial)
	tmc.lock.Unlock()
	tokenCh := make(chan struct{}, 1)
	defer close(tokenCh)
	tmc.regTokenCh <- tokenCh
	for rand.Int63n(int64(tmc.params.tableLevels[id.level])) != 0 {
		tokenCh <- struct{}{}
		if stop() {
			return nil
		}
	}
	tmc.lock.Lock()
	tmc.partial[id.level] = tmc.partial[id.level].Difference(t)
	tmc.complete[id.level] = tmc.complete[id.level].Union(t)
	fmt.Println("t3", tmc.complete, tmc.partial)
	tmc.lock.Unlock()
	return nil
}

func (tmc *testMergeControl) requestBlockTable(blockNumber uint64) (common.RangeSet[uint64], bool) {
	tmc.lock.Lock()
	defer tmc.lock.Unlock()

	var sent bool
	select {
	case tmc.blockTableReqCh <- blockNumber:
		sent = true
		tmc.expectedBlockTables = tmc.expectedBlockTables.Union(common.SingleRangeSet[uint64](common.NewRange[uint64](blockNumber, 1)))
	default:
	}
	return tmc.expectedBlockTables, sent
}
