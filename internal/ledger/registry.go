package ledger

// Kinds returns every event kind in a stable order. Documentation and the console use the same
// registry rather than maintaining a second list.
func Kinds() []Kind {
	return []Kind{
		KindTaskStarted, KindTaskEnded, KindTurnStarted, KindTurnEnded,
		KindInstanceStarted, KindInstanceEnded,
		KindLineageResolved, KindLineageUnresolved,
		KindDelegationSpawn, KindDelegationReturn,
		KindContentObserved, KindContextAssembled, KindContextCompacted,
		KindModelCallProposed, KindModelCallExecuted, KindModelAttempt,
		KindToolCallProposed, KindToolCallAuthorized, KindToolCallExecuted, KindToolCallUnobserved,
		KindToolResultObserved, KindGateDecision,
		KindPolicyChange, KindModelChange,
		KindApprovalRequested, KindApprovalGranted, KindApprovalDenied, KindApprovalConsumed,
		KindResponseDeleted, KindCaptureHeartbeat,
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
