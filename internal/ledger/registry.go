package ledger

// Known reports whether a kind belongs to the registry. The append path rejects an unknown kind:
// accepting it would seal an event no reducer, reference table or verifier understands, so the
// security meaning of the chain would silently lose an entry.
func Known(kind Kind) bool {
	_, found := knownKinds[kind]
	return found
}

var knownKinds = func() map[Kind]struct{} {
	known := make(map[Kind]struct{})
	for _, kind := range Kinds() {
		known[kind] = struct{}{}
	}
	return known
}()

// Kinds returns every event kind in a stable order. Documentation and the console use the same
// registry rather than maintaining a second list.
func Kinds() []Kind {
	return []Kind{
		KindTaskStarted, KindTaskEnded, KindTurnStarted, KindTurnEnded,
		KindInstanceStarted, KindInstanceEnded,
		KindLineageResolved, KindLineageUnresolved,
		KindDelegationSpawn, KindDelegationReturn,
		KindContentObserved, KindContextAssembled,
		KindModelCallProposed, KindModelCallExecuted, KindModelAttempt,
		KindToolCallProposed, KindToolCallAuthorized, KindToolCallExecuted, KindToolCallUnobserved,
		KindToolResultObserved, KindGateDecision,
		KindPolicyChange, KindModelChange,
		KindApprovalRequested, KindApprovalGranted, KindApprovalDenied, KindApprovalConsumed,
		KindCapabilityGranted, KindCapabilityConsumed, KindDelegationGranted,
		KindResponseDeleted,
	}
}

func Boundaries() []Boundary {
	return []Boundary{
		BoundaryRoot, BoundaryIngress, BoundaryContext, BoundaryAction,
		BoundaryRecovery, BoundaryControl, BoundaryLineage, BoundaryLifecycle,
	}
}

func Actors() []Actor {
	return []Actor{ActorGateway, ActorModel, ActorTool, ActorHuman}
}

// TaskKinds returns the kinds that belong to the task authority chain. They are never written to
// an agent instance chain.
func TaskKinds() []Kind {
	return []Kind{
		KindApprovalRequested, KindApprovalGranted, KindApprovalDenied, KindApprovalConsumed,
		KindCapabilityGranted, KindCapabilityConsumed, KindDelegationGranted,
	}
}
