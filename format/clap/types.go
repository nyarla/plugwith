package clap

import "fmt"

// Format is the name used for CLAP plugins in reports.
const Format = "CLAP"

// Version is a CLAP API/ABI version.
type Version struct {
	Major    uint32 `json:"major"`
	Minor    uint32 `json:"minor"`
	Revision uint32 `json:"revision"`
}

// String implements fmt.Stringer.
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Revision)
}

// Compatible reports whether the version is compatible with this host.
// Versions 0.x.y were used while the API was unstable; everything from 1.0
// onwards is compatible (see clap_version_is_compatible in clap/version.h).
func (v Version) IsCompatible() bool { return v.Major >= 1 }
