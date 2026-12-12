package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import "unsafe"

// ProgramList is one program list from IUnitInfo.
type ProgramList struct {
	ID           int32
	Name         string
	ProgramCount int
	// UnitID is the IUnitInfo unit that references this list, or -1 when
	// the controller does not map the list to a unit. Program selection is
	// controlled by the program change parameter of this unit.
	UnitID int32
	// Programs is filled by Module.Probe and Instance.Describe. ProgramLists
	// leaves it nil because fetching every name is comparatively expensive.
	Programs []string
}

// ProgramLists returns the program lists exposed by the edit controller. The
// VST3 API does not provide a generic "select program" call; hosts switch
// programs through a parameter flagged as a program change.
func (i *Instance) ProgramLists() []ProgramList {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil
	}
	count := int(C.pwvst3_instance_program_list_count(i.ptr))
	if count <= 0 {
		return nil
	}
	lists := make([]ProgramList, 0, count)
	for index := 0; index < count; index++ {
		var info C.pwvst3_program_list_info
		if C.pwvst3_instance_program_list_info(i.ptr, C.int32_t(index), &info) == 0 {
			continue
		}
		lists = append(lists, ProgramList{
			ID:           int32(info.id),
			Name:         C.GoString(&info.name[0]),
			ProgramCount: int(info.program_count),
			UnitID:       int32(info.unit_id),
		})
	}
	return lists
}

// ProgramName returns the name of one program in a program list. The second
// result is false when the list or index is invalid.
func (i *Instance) ProgramName(listID int32, programIndex int) (string, bool) {
	if i == nil || programIndex < 0 {
		return "", false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return "", false
	}
	buf := make([]byte, 256)
	if C.pwvst3_instance_program_name(i.ptr, C.int32_t(listID), C.int32_t(programIndex),
		(*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) == 0 {
		return "", false
	}
	for index, b := range buf {
		if b == 0 {
			return string(buf[:index]), true
		}
	}
	return string(buf), true
}

// maxProgramNames bounds a program list walk. The VST3 SDK's own host helpers
// use a similar limit and a plugin that lies about programCount must not make
// the host allocate or loop without bound.
const maxProgramNames = MaxParameters

// ProgramNames returns all program names of a program list. It stops at the
// reported program count, capped at maxProgramNames.
func (i *Instance) ProgramNames(listID int32) []string {
	lists := i.ProgramLists()
	for _, list := range lists {
		if list.ID != listID {
			continue
		}
		count := list.ProgramCount
		if count > maxProgramNames {
			count = maxProgramNames
		}
		if count < 0 {
			count = 0
		}
		names := make([]string, 0, count)
		for index := 0; index < count; index++ {
			if name, ok := i.ProgramName(listID, index); ok {
				names = append(names, name)
			} else {
				names = append(names, "")
			}
		}
		return names
	}
	return nil
}
