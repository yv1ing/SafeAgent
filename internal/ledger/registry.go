package ledger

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
		KindCapabilityGranted, KindDelegationGranted,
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
		KindCapabilityGranted, KindDelegationGranted,
	}
}
