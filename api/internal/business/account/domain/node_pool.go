package domain

// ProvisioningState tells whether a node can be added now, and if not, why.
type ProvisioningState string

const (
	ProvisioningAvailable    ProvisioningState = "available"
	ProvisioningUnsupported  ProvisioningState = "unsupported"   // the platform has fixed nodes
	ProvisioningLimitReached ProvisioningState = "limit_reached" // MAX_LND_NODES nodes exist
	ProvisioningStarting     ProvisioningState = "starting"      // a requested node is not listed yet
	ProvisioningUnavailable  ProvisioningState = "unavailable"   // the platform did not answer
)

// NodePool is the nodes of the platform: those a user can be given, and those still starting.
type NodePool struct {
	// Free are the existing nodes assigned to no account.
	Free []string
	// Starting are the nodes requested from the platform that no one can use yet.
	Starting []string
	// Count is the number of nodes the platform runs or starts; Max the limit.
	Count, Max   int
	Provisioning ProvisioningState
}
