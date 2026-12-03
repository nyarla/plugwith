package jack

// portPlan describes the JACK ports that reflect a plugin's type and declared
// connectivity.
type portPlan struct {
	audioIn  int
	audioOut int
	midiIn   bool
	midiOut  bool
}
