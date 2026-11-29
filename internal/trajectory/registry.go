package trajectory

// Kinds returns every event kind in a stable order. Documentation and the console use the same
// registry rather than maintaining a second list.
func Kinds() []Kind {
	return []Kind{
		KindTrajectoryStart, KindObservation, KindContextAssemble, KindContextCompact,
		KindMemoryWrite, KindMemoryConsolidate, KindMemoryRead,
		KindActionProposed, KindActionAuthorized, KindActionExecuted, KindExternalEffect,
		KindRollback, KindDelegationSpawn, KindDelegationReturn,
		KindToolRegistryChange, KindPolicyChange, KindModelChange,
		KindApprovalRequested, KindApprovalGranted, KindApprovalDenied, KindApprovalConsumed,
		KindResponseDeleted, KindCaptureHeartbeat, KindTrajectoryEnd, KindGateDecision,
	}
}

func Boundaries() []Boundary {
	return []Boundary{BoundaryRoot, BoundaryIngress, BoundaryContext, BoundaryMemory, BoundaryAction, BoundaryRecovery, BoundaryControl}
}

func Actors() []Actor {
	return []Actor{ActorGateway, ActorModel, ActorTool, ActorHuman, ActorHarness}
}
