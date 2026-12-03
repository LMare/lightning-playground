package lightninghttp

import (
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
)

// The model of the channelGraph template. Every number is formatted here: the template only
// prints. Every color comes from this file or is validated by it.

const (
	nodeRadius     = 22.0
	maxNameRunes   = 40
	greyFill       = "#9ca3af"
	neutralStroke  = "#6b7280"
	side1Stroke    = "#2563eb"
	side2Stroke    = "#d97706"
	viewBoxHeight  = 690
	legendTop      = 616
	unknownBalance = "unknown"
)

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// fillOf is the announced color when it is a "#rrggbb", else a grey: the color of a node is its
// own word and never lands in the page unchecked.
func fillOf(color string) string {
	if hexColor.MatchString(color) {
		return color
	}
	return greyFill
}

type graphNodeView struct {
	PubKey  string
	Name    string
	Tooltip string
	Fill    string
	X, Y    string
	LabelY  string
	NoteY   string
	Self    bool
	NodeID  string
}

type graphSegment struct {
	X1, Y1, X2, Y2 string
	Stroke         string
}

type graphChannelView struct {
	Point        string
	Status       string
	StatusLabel  string
	Node1Name    string
	Node2Name    string
	Node1Key     string
	Node2Key     string
	Capacity     int64
	BalanceKnown bool
	Balance1     int64
	Balance2     int64
	Tooltip      string
	Width        string
	Dash         string
	Segments     []graphSegment
}

type graphLegendItem struct {
	Label         string
	Dash          string
	X1, X2, TextX string
	Y, TextY      string
}

// channelGraphView is the model of the channelGraph template.
type channelGraphView struct {
	NoNode       bool
	Unread       []string
	Nodes        []graphNodeView
	Channels     []graphChannelView
	Summary      string
	ViewBox      string
	Legend       []graphLegendItem
	LegendNote1  string
	LegendNote2  string
	LegendNote1Y string
	LegendNote2Y string
}

// statusDash is the stroke pattern of a state: the state never relies on color alone.
func statusDash(s domain.ChannelStatus) string {
	switch s {
	case domain.ChannelInactive:
		return "2 6"
	case domain.ChannelPendingOpen:
		return "10 6"
	case domain.ChannelClosing, domain.ChannelForceClosing:
		return "12 4 2 4"
	default:
		return "none"
	}
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

// shortName cuts a long name; the full one stays in the table.
func shortName(s string) string {
	runes := []rune(s)
	if len(runes) <= maxNameRunes {
		return s
	}
	return string(runes[:maxNameRunes-1]) + "…"
}

// nodeName is what names a node on the picture: its label, else its alias, else a short public key.
func nodeName(n domain.GraphNode) string {
	if name := n.DisplayName(); name != string(n.PubKey) {
		return shortName(name)
	}
	key := string(n.PubKey)
	if len(key) > 16 {
		return key[:10] + "…" + key[len(key)-4:]
	}
	return key
}

func toChannelGraphView(g domain.ChannelGraph, noNode bool) channelGraphView {
	view := channelGraphView{NoNode: noNode, ViewBox: fmt.Sprintf("0 0 %d %d", int(viewBoxSize), viewBoxHeight)}
	for _, id := range g.Unread {
		view.Unread = append(view.Unread, id.String())
	}

	self := make(map[domain.PeerPubKey]bool, len(g.Self))
	for _, key := range g.Self {
		self[key] = true
	}
	positions := layoutNodes(len(g.Nodes))
	index := make(map[domain.PeerPubKey]int, len(g.Nodes))
	names := make(map[domain.PeerPubKey]string, len(g.Nodes))
	for i, n := range g.Nodes {
		index[n.PubKey] = i
		names[n.PubKey] = nodeName(n)
		tooltip := names[n.PubKey] + " - " + string(n.PubKey)
		if n.NodeID != "" {
			tooltip += " - " + n.NodeID.String()
		}
		p := positions[i]
		view.Nodes = append(view.Nodes, graphNodeView{
			PubKey: string(n.PubKey), Name: names[n.PubKey], Tooltip: tooltip, Fill: fillOf(n.Color),
			X: num(p.X), Y: num(p.Y), LabelY: num(p.Y + nodeRadius + 16), NoteY: num(p.Y + nodeRadius + 30),
			Self: self[n.PubKey], NodeID: n.NodeID.String(),
		})
	}

	var maxCapacity int64
	pairs := map[[2]int][]int{} // channels joining the same two nodes, by pair of node indexes
	for i, c := range g.Channels {
		maxCapacity = max(maxCapacity, c.CapacitySat)
		a, b := index[c.Node1], index[c.Node2]
		pair := [2]int{min(a, b), max(a, b)}
		pairs[pair] = append(pairs[pair], i)
	}
	offsetOf := make(map[int]float64, len(g.Channels))
	for _, members := range pairs {
		for k, offset := range parallelOffsets(len(members)) {
			offsetOf[members[k]] = offset
		}
	}

	for i, c := range g.Channels {
		view.Channels = append(view.Channels, toGraphChannelView(c, names, positions, index, offsetOf[i], maxCapacity))
	}

	view.Summary = fmt.Sprintf("%d nodes and %d channels. The table below lists every channel with its capacity and balances.", len(g.Nodes), len(g.Channels))
	view.Legend = []graphLegendItem{
		{Label: "active", Dash: statusDash(domain.ChannelActive)},
		{Label: "inactive", Dash: statusDash(domain.ChannelInactive)},
		{Label: "opening", Dash: statusDash(domain.ChannelPendingOpen)},
		{Label: "closing or force closing", Dash: statusDash(domain.ChannelClosing)},
	}
	// the legend is laid out on two rows of two entries
	for i := range view.Legend {
		row, col := i/2, i%2
		y := float64(legendTop + 20*row)
		x := float64(20 + 300*col)
		view.Legend[i].Y = num(y)
		view.Legend[i].TextY = num(y + 4)
		view.Legend[i].X1, view.Legend[i].X2, view.Legend[i].TextX = num(x), num(x+50), num(x+60)
	}
	view.LegendNote1 = "The segment next to a node is the balance on its side of the channel; a thicker line is a larger capacity."
	view.LegendNote2 = "A thick ring marks your node."
	view.LegendNote1Y = num(legendTop + 52)
	view.LegendNote2Y = num(legendTop + 68)
	return view
}

func toGraphChannelView(c domain.GraphChannel, names map[domain.PeerPubKey]string, positions []point, index map[domain.PeerPubKey]int, offset float64, maxCapacity int64) graphChannelView {
	cv := graphChannelView{
		Point: c.Point.String(), Status: string(c.Status), StatusLabel: channelStatusLabel(c.Status),
		Node1Name: names[c.Node1], Node2Name: names[c.Node2], Node1Key: string(c.Node1), Node2Key: string(c.Node2),
		Capacity: c.CapacitySat, BalanceKnown: c.BalanceKnown, Balance1: c.Balance1Sat, Balance2: c.Balance2Sat,
		Width: num(strokeWidth(c.CapacitySat, maxCapacity)), Dash: statusDash(c.Status),
	}
	cv.Tooltip = fmt.Sprintf("%s - %s: capacity %d sat, %s", cv.Node1Name, cv.Node2Name, c.CapacitySat, cv.StatusLabel)
	if c.BalanceKnown {
		cv.Tooltip += fmt.Sprintf(", balance %d / %d sat", c.Balance1Sat, c.Balance2Sat)
	} else {
		cv.Tooltip += ", balances " + unknownBalance
	}

	// the line is shifted along the normal of the pair, the same way whichever endpoint comes first
	a, b := positions[index[c.Node1]], positions[index[c.Node2]]
	lo, hi := a, b
	if index[c.Node1] > index[c.Node2] {
		lo, hi = b, a
	}
	dx, dy := hi.X-lo.X, hi.Y-lo.Y
	if length := math.Hypot(dx, dy); length > 0 {
		nx, ny := -dy/length, dx/length
		a = point{a.X + nx*offset, a.Y + ny*offset}
		b = point{b.X + nx*offset, b.Y + ny*offset}
	}
	if !c.BalanceKnown {
		cv.Segments = []graphSegment{{X1: num(a.X), Y1: num(a.Y), X2: num(b.X), Y2: num(b.Y), Stroke: neutralStroke}}
		return cv
	}
	ratio := splitRatio(c.Balance1Sat, c.CapacitySat)
	split := point{a.X + (b.X-a.X)*ratio, a.Y + (b.Y-a.Y)*ratio}
	cv.Segments = []graphSegment{
		{X1: num(a.X), Y1: num(a.Y), X2: num(split.X), Y2: num(split.Y), Stroke: side1Stroke},
		{X1: num(split.X), Y1: num(split.Y), X2: num(b.X), Y2: num(b.Y), Stroke: side2Stroke},
	}
	return cv
}
