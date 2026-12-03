package lightninghttp

import "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"

// DTOs expose the domain over HTTP. The field names are also used by the HTML templates.

type nodeSummaryDTO struct {
	Id          string `json:"id"`
	Alias       string `json:"alias"`
	Color       string `json:"color"`
	WalletState string `json:"walletState"`
	WalletLabel string `json:"walletLabel"`
}

type nodeInfoDTO struct {
	Alias               string   `json:"alias"`
	Color               string   `json:"color"`
	NumPendingChannels  uint32   `json:"numPendingChannels"`
	NumActiveChannels   uint32   `json:"numActiveChannels"`
	NumInactiveChannels uint32   `json:"numInactiveChannels"`
	NumPeers            uint32   `json:"numPeers"`
	BlockHeight         uint32   `json:"blockHeight"`
	Network             string   `json:"network"`
	Uris                []string `json:"uris"`
	SyncedToChain       bool     `json:"syncedToChain"`
	SyncedToGraph       bool     `json:"syncedToGraph"`
}

func toNodeSummaryDTOs(nodes []domain.NodeSummary) []nodeSummaryDTO {
	dtos := make([]nodeSummaryDTO, 0, len(nodes))
	for _, n := range nodes {
		dtos = append(dtos, nodeSummaryDTO{Id: n.ID.String(), Alias: n.Alias, Color: n.Color,
			WalletState: string(n.WalletState), WalletLabel: walletLabel(n.WalletState)})
	}
	return dtos
}

func toNodeInfoDTO(n domain.NodeInfo) nodeInfoDTO {
	return nodeInfoDTO{
		Alias:               n.Alias,
		Color:               n.Color,
		NumPendingChannels:  n.NumPendingChannels,
		NumActiveChannels:   n.NumActiveChannels,
		NumInactiveChannels: n.NumInactiveChannels,
		NumPeers:            n.NumPeers,
		BlockHeight:         n.BlockHeight,
		Network:             n.Network,
		Uris:                n.URIs,
		SyncedToChain:       n.SyncedToChain,
		SyncedToGraph:       n.SyncedToGraph,
	}
}

// walletLabel groups the wallet states into the labels shown in the node list.
func walletLabel(s domain.WalletState) string {
	switch s {
	case domain.WalletServerActive:
		return "Unlocked"
	case domain.WalletRPCActive, domain.WalletUnlocked, domain.WalletWaitingToStart:
		return "Starting"
	case domain.WalletLocked:
		return "Locked"
	case domain.WalletNonExisting:
		return "No wallet"
	case domain.WalletUnreachable:
		return "Unreachable"
	default:
		return "Unknown"
	}
}

type channelDTO struct {
	ChannelPoint     string `json:"channelPoint"`
	RemotePubKey     string `json:"remotePubKey"`
	CapacitySat      int64  `json:"capacitySat"`
	LocalBalanceSat  int64  `json:"localBalanceSat"`
	RemoteBalanceSat int64  `json:"remoteBalanceSat"`
	Status           string `json:"status"`
	StatusLabel      string `json:"statusLabel"`
	Closable         bool   `json:"closable"`
	PeerLabel        string `json:"peerLabel"`
}

// channelsView is the model of the HTMX channels template.
type channelsView struct {
	NodeID   string
	Channels []channelDTO
}

type closeChannelDTO struct {
	ClosingTxID string `json:"closingTxId"`
}

func toChannelDTOs(channels []domain.Channel) []channelDTO {
	dtos := make([]channelDTO, 0, len(channels))
	for _, c := range channels {
		dtos = append(dtos, channelDTO{
			ChannelPoint:     c.Point.String(),
			RemotePubKey:     c.RemotePubKey,
			CapacitySat:      c.CapacitySat,
			LocalBalanceSat:  c.LocalBalanceSat,
			RemoteBalanceSat: c.RemoteBalanceSat,
			Status:           string(c.Status),
			StatusLabel:      channelStatusLabel(c.Status),
			Closable:         c.IsClosable(),
			PeerLabel:        c.PeerLabel,
		})
	}
	return dtos
}

func channelStatusLabel(s domain.ChannelStatus) string {
	switch s {
	case domain.ChannelActive:
		return "Active"
	case domain.ChannelInactive:
		return "Inactive"
	case domain.ChannelPendingOpen:
		return "Opening"
	case domain.ChannelClosing:
		return "Closing"
	case domain.ChannelForceClosing:
		return "Force closing"
	default:
		return "Unknown"
	}
}

type onChainBalanceDTO struct {
	ConfirmedSat      int64 `json:"confirmedSat"`
	UnconfirmedSat    int64 `json:"unconfirmedSat"`
	TotalSat          int64 `json:"totalSat"`
	LockedSat         int64 `json:"lockedSat"`
	ReservedAnchorSat int64 `json:"reservedAnchorSat"`
}

type channelBalanceDTO struct {
	LocalSat             int64 `json:"localSat"`
	RemoteSat            int64 `json:"remoteSat"`
	PendingOpenLocalSat  int64 `json:"pendingOpenLocalSat"`
	PendingOpenRemoteSat int64 `json:"pendingOpenRemoteSat"`
	UnsettledLocalSat    int64 `json:"unsettledLocalSat"`
	UnsettledRemoteSat   int64 `json:"unsettledRemoteSat"`
	TotalLocalSat        int64 `json:"totalLocalSat"`
}

type balanceDTO struct {
	OnChain  onChainBalanceDTO `json:"onChain"`
	Channels channelBalanceDTO `json:"channels"`
	TotalSat int64             `json:"totalSat"`
}

func toBalanceDTO(b domain.Balance) balanceDTO {
	return balanceDTO{
		OnChain: onChainBalanceDTO{
			ConfirmedSat:      b.OnChain.ConfirmedSat,
			UnconfirmedSat:    b.OnChain.UnconfirmedSat,
			TotalSat:          b.OnChain.TotalSat(),
			LockedSat:         b.OnChain.LockedSat,
			ReservedAnchorSat: b.OnChain.ReservedAnchorSat,
		},
		Channels: channelBalanceDTO{
			LocalSat:             b.Channels.LocalSat,
			RemoteSat:            b.Channels.RemoteSat,
			PendingOpenLocalSat:  b.Channels.PendingOpenLocalSat,
			PendingOpenRemoteSat: b.Channels.PendingOpenRemoteSat,
			UnsettledLocalSat:    b.Channels.UnsettledLocalSat,
			UnsettledRemoteSat:   b.Channels.UnsettledRemoteSat,
			TotalLocalSat:        b.Channels.TotalLocalSat(),
		},
		TotalSat: b.TotalSat(),
	}
}

// nodesView is the model of the HTMX nodes template: the rows and the node whose panel is open.
type nodesView struct {
	Selected string
	// RestoreOnly is the node offering no wallet creation, "" for none.
	RestoreOnly string
	Nodes       []nodeSummaryDTO
}

// walletCreatedDTO is the JSON answer of a successful wallet creation: the 24-word seed, shown
// once.
type walletCreatedDTO struct {
	Mnemonic []string `json:"mnemonic"`
}

// walletSeedView is the model of the HTMX walletSeed template.
type walletSeedView struct {
	NodeID string
	Words  []string
}

// nodeInfoView is the model of the HTMX nodeInfo template.
type nodeInfoView struct {
	NodeID string
	Info   nodeInfoDTO
}

// peerLabelDTO is a peer and the name given to it.
type peerLabelDTO struct {
	PubKey string `json:"pubKey"`
	Label  string `json:"label"`
}

func toPeerLabelDTOs(labels []domain.PeerLabel) []peerLabelDTO {
	dtos := make([]peerLabelDTO, 0, len(labels))
	for _, l := range labels {
		dtos = append(dtos, peerLabelDTO{PubKey: string(l.PubKey), Label: l.Label})
	}
	return dtos
}

type graphNodeDTO struct {
	PubKey string `json:"pubKey"`
	Alias  string `json:"alias"`
	Color  string `json:"color"`
	Label  string `json:"label"`
	NodeID string `json:"nodeId,omitempty"`
	Self   bool   `json:"self"`
}

type graphChannelDTO struct {
	ChannelPoint string `json:"channelPoint"`
	Node1        string `json:"node1"`
	Node2        string `json:"node2"`
	CapacitySat  int64  `json:"capacitySat"`
	Status       string `json:"status"`
	// the balances are pointers: an unknown one is absent, a known 0 is shown
	Balance1Sat *int64 `json:"balance1Sat,omitempty"`
	Balance2Sat *int64 `json:"balance2Sat,omitempty"`
}

type channelGraphDTO struct {
	Nodes       []graphNodeDTO    `json:"nodes"`
	Channels    []graphChannelDTO `json:"channels"`
	UnreadNodes []string          `json:"unreadNodes"`
}

func toChannelGraphDTO(g domain.ChannelGraph) channelGraphDTO {
	self := make(map[domain.PeerPubKey]bool, len(g.Self))
	for _, key := range g.Self {
		self[key] = true
	}
	dto := channelGraphDTO{
		Nodes:       make([]graphNodeDTO, 0, len(g.Nodes)),
		Channels:    make([]graphChannelDTO, 0, len(g.Channels)),
		UnreadNodes: make([]string, 0, len(g.Unread)),
	}
	for _, n := range g.Nodes {
		dto.Nodes = append(dto.Nodes, graphNodeDTO{PubKey: string(n.PubKey), Alias: n.Alias, Color: n.Color,
			Label: n.Label, NodeID: n.NodeID.String(), Self: self[n.PubKey]})
	}
	for _, c := range g.Channels {
		channel := graphChannelDTO{ChannelPoint: c.Point.String(), Node1: string(c.Node1), Node2: string(c.Node2),
			CapacitySat: c.CapacitySat, Status: string(c.Status)}
		if c.BalanceKnown {
			one, two := c.Balance1Sat, c.Balance2Sat
			channel.Balance1Sat, channel.Balance2Sat = &one, &two
		}
		dto.Channels = append(dto.Channels, channel)
	}
	for _, id := range g.Unread {
		dto.UnreadNodes = append(dto.UnreadNodes, id.String())
	}
	return dto
}
