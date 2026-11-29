package domain

// NodeAvailability is what the UI needs to decide what to show and offer for a node: the full
// panel, a call to action, or nothing actionable yet.
type NodeAvailability string

const (
	NodeUsable      NodeAvailability = "usable"      // fully active and the RPC answers
	NodeLocked      NodeAvailability = "locked"      // needs the password
	NodeNoWallet    NodeAvailability = "no_wallet"   // no wallet yet, can be created
	NodeStarting    NodeAvailability = "starting"    // on its way to usable, nothing to do but wait
	NodeUnreachable NodeAvailability = "unreachable" // could not be queried at all
)

// AvailabilityOf derives the availability of a node from its wallet state and whether the RPC
// answers (only meaningful, and only asked, when the state is fully active).
func AvailabilityOf(state WalletState, rpcAnswers bool) NodeAvailability {
	switch state {
	case WalletServerActive:
		if rpcAnswers {
			return NodeUsable
		}
		return NodeStarting
	case WalletUnlocked, WalletRPCActive, WalletWaitingToStart:
		return NodeStarting
	case WalletLocked:
		return NodeLocked
	case WalletNonExisting:
		return NodeNoWallet
	default:
		return NodeUnreachable
	}
}
