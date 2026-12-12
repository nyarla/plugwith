package vst3

import (
	"math"

	core "github.com/nyarla/plugwith/lib/vst3"
)

// ProgramLists returns the program lists exposed by the edit controller.
// Program names are not fetched here; use ProgramNames or ProgramName for
// them. A plugin without an edit controller or program list returns nil.
//
// The VST3 API has no generic "select program" call. Program switching is
// done through the parameter flagged as a program change for the list's
// unit, which SetProgram implements.
func (i *Instance) ProgramLists() []ProgramList {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil
	}
	lists := i.core.ProgramLists()
	if len(lists) == 0 {
		return nil
	}
	out := make([]ProgramList, 0, len(lists))
	for _, list := range lists {
		out = append(out, ProgramList{
			ID:    list.ID,
			Name:  list.Name,
			Count: list.ProgramCount,
		})
	}
	return out
}

// ProgramNames returns every program name of a program list. The result has
// one entry per program reported by the list; an entry is empty when the
// controller does not provide that name. An unknown list returns nil.
func (i *Instance) ProgramNames(listID int32) []string {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil
	}
	names := i.core.ProgramNames(listID)
	if len(names) == 0 {
		return nil
	}
	return append([]string(nil), names...)
}

// ProgramName returns the name of one program in a program list. The second
// result is false when the list is unknown or empty, the index is outside the
// list, or the instance is closed.
func (i *Instance) ProgramName(listID int32, programIndex int) (string, bool) {
	if i == nil || programIndex < 0 {
		return "", false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return "", false
	}
	list, ok := programListByID(i.core, listID)
	if !ok || list.ProgramCount <= 0 || programIndex >= list.ProgramCount {
		return "", false
	}
	return i.core.ProgramName(listID, programIndex)
}

// CurrentProgram returns the current program index of a program list. The
// value is read from the list unit's program change parameter. The second
// result is false when the list is empty, has no program change parameter,
// the parameter has no discrete steps, or the normalized value does not map
// to a program of the list.
func (i *Instance) CurrentProgram(listID int32) (int, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, false
	}
	list, ok := programListByID(i.core, listID)
	if !ok || list.ProgramCount <= 0 {
		return 0, false
	}
	parameter, ok := programChangeParameter(i.core, list)
	if !ok {
		return 0, false
	}
	value, ok := i.core.ParameterValue(parameter.ID)
	if !ok {
		return 0, false
	}
	return programIndex(value, parameter.StepCount, list.ProgramCount)
}

// SetProgram selects a program of a program list by setting the unit's
// program change parameter. The normalized value is index / stepCount, which
// is the mapping the VST3 SDK documents for discrete parameters. It returns
// false when the list or index is invalid, the controller has no program
// change parameter for the list, the parameter is read-only, or the program
// count and step count are inconsistent.
//
// The value is queued for the next process call and applied to the edit
// controller immediately, so CurrentProgram observes it on controllers that
// update getParamNormalized synchronously.
func (i *Instance) SetProgram(listID int32, programIndex int) bool {
	if i == nil || programIndex < 0 {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return false
	}
	list, ok := programListByID(i.core, listID)
	if !ok || list.ProgramCount <= 0 || programIndex >= list.ProgramCount {
		return false
	}
	parameter, ok := programChangeParameter(i.core, list)
	if !ok || parameter.ReadOnly() {
		return false
	}
	value, ok := normalizedProgramValue(programIndex, parameter.StepCount, list.ProgramCount)
	if !ok {
		return false
	}
	return i.core.SetParameterValue(parameter.ID, value)
}

// programListByID finds one program list without fetching every program name.
func programListByID(inst *core.Instance, listID int32) (core.ProgramList, bool) {
	for _, list := range inst.ProgramLists() {
		if list.ID == listID {
			return list, true
		}
	}
	return core.ProgramList{}, false
}

// programChangeParameter finds the program change parameter of the unit that
// references list. A controller that does not map the list to a unit leaves
// UnitID at -1; in that case a single program change parameter is used so
// plugins with incomplete unit metadata still work. Multiple candidates are
// ambiguous and are rejected instead of selecting an arbitrary unit.
func programChangeParameter(inst *core.Instance, list core.ProgramList) (core.Parameter, bool) {
	count := inst.ParameterCount()
	var fallback core.Parameter
	var match core.Parameter
	fallbacks := 0
	matches := 0
	for index := 0; index < count; index++ {
		parameter, ok := inst.Parameter(index)
		if !ok || !parameter.IsProgramChange() {
			continue
		}
		if list.UnitID >= 0 {
			if parameter.UnitID == list.UnitID {
				if matches == 0 {
					match = parameter
				}
				matches++
			}
			continue
		}
		if fallbacks == 0 {
			fallback = parameter
		}
		fallbacks++
	}
	if list.UnitID >= 0 && matches == 1 {
		return match, true
	}
	if list.UnitID < 0 && fallbacks == 1 {
		return fallback, true
	}
	return core.Parameter{}, false
}

// programIndex maps a normalized program change value to a program index.
func programIndex(value float64, stepCount int32, programCount int) (int, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) || stepCount <= 0 {
		return 0, false
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	index := int(math.Round(value * float64(stepCount)))
	if index > int(stepCount) {
		index = int(stepCount)
	}
	if programCount > 0 && index >= programCount {
		return 0, false
	}
	return index, true
}

// normalizedProgramValue maps a program index to the normalized value of a
// program change parameter. A list with one program is valid only when the
// parameter has at least one step; a continuous program change parameter
// cannot distinguish programs.
func normalizedProgramValue(programIndex int, stepCount int32, programCount int) (float64, bool) {
	if programIndex < 0 || programCount <= 0 || programIndex >= programCount || stepCount <= 0 {
		return 0, false
	}
	if programIndex > int(stepCount) {
		return 0, false
	}
	return float64(programIndex) / float64(stepCount), true
}
