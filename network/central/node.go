package central

import (
	"time"

	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type nodeState struct {
	id           string
	seq          uint64
	conn         *transport.Conn
	role         proto.NodeRole
	name         string
	capabilities []string
	udpEndpoint  *proto.UDPEndpoint
	catalog      []proto.CatalogEntry
	connectedAt  time.Time
	lastSeen     time.Time
	expiring     bool
}

func (st *nodeState) snapshotLocked() Node {
	return Node{
		ID:           st.id,
		Role:         st.role,
		Name:         st.name,
		Capabilities: append([]string(nil), st.capabilities...),
		UDPEndpoint:  cloneEndpoint(st.udpEndpoint),
		Catalog:      append([]proto.CatalogEntry(nil), st.catalog...),
		ConnectedAt:  st.connectedAt,
		LastSeen:     st.lastSeen,
	}
}
