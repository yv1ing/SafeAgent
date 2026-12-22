// Package access is the shared vocabulary of the management use cases: who is acting, which
// failures are expected, and the text invariants every input satisfies.
package access

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

const MaximumNameLength = 120

// Role is a project membership role. Administrator is the global superuser flag, not a project role.
type Role string

const (
	Viewer   Role = "viewer"
	Approver Role = "approver"
	Admin    Role = "admin"
)

func ParseRole(value string) (Role, error) {
	switch role := Role(strings.TrimSpace(value)); role {
	case Viewer, Approver, Admin:
		return role, nil
	}
	return "", Invalid("invalid_project_role")
}

func (role Role) rank() int {
	switch role {
	case Viewer:
		return 1
	case Approver:
		return 2
	case Admin:
		return 3
	}
	return 0
}

func (role Role) Allows(minimum Role) bool { return role.rank() >= minimum.rank() }

// CanApprove admits an approver and above; CanConfigure admits only a project administrator.
func (role Role) CanApprove() bool   { return role.Allows(Approver) }
func (role Role) CanConfigure() bool { return role.Allows(Admin) }

type Actor struct {
	UserID        string
	Administrator bool
}

// Kind classifies an expected failure; the transport layer decides how to present each kind.
type Kind int

const (
	KindInvalid Kind = iota + 1
	KindUnauthenticated
	KindForbidden
	KindNotFound
	KindConflict
)

// Failure is an expected outcome of a use case. Code is a stable machine-readable reason.
type Failure struct {
	Kind Kind
	Code string
}

func (failure *Failure) Error() string { return failure.Code }

func Invalid(code string) error         { return &Failure{Kind: KindInvalid, Code: code} }
func Unauthenticated(code string) error { return &Failure{Kind: KindUnauthenticated, Code: code} }
func Denied(code string) error          { return &Failure{Kind: KindForbidden, Code: code} }
func Forbidden() error                  { return Denied("forbidden") }
func NotFound() error                   { return &Failure{Kind: KindNotFound, Code: "not_found"} }
func Conflict(code string) error        { return &Failure{Kind: KindConflict, Code: code} }

// Translate maps repository outcomes onto service outcomes; services call it once per repository
// call so transport code never needs the repository's vocabulary. Other errors pass through and
// surface as internal errors.
func Translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrTaskNotFound):
		return NotFound()
	case errors.Is(err, repository.ErrVersionConflict):
		return Conflict("version_conflict")
	}
	return err
}

func (actor Actor) RequireAdmin() error {
	if !actor.Administrator {
		return Forbidden()
	}
	return nil
}

// ProjectAccess is what RequireProject needs from storage.
type ProjectAccess interface {
	Project(ctx context.Context, id string) (*entity.Project, error)
	Membership(ctx context.Context, projectID, userID string) (string, bool, error)
}

// ProjectRole resolves the actor's role in an existing project. Administrators are admitted to every
// project as its administrator; non-members get the same not-found answer as a missing project.
func (actor Actor) ProjectRole(ctx context.Context, access ProjectAccess, projectID string) (Role, error) {
	if actor.Administrator {
		if _, err := access.Project(ctx, projectID); err != nil {
			return "", Translate(err)
		}
		return Admin, nil
	}
	stored, member, err := access.Membership(ctx, projectID, actor.UserID)
	if err != nil {
		return "", err
	}
	if !member {
		return "", NotFound()
	}
	role, err := ParseRole(stored)
	if err != nil {
		return "", Forbidden()
	}
	return role, nil
}

// RequireProject admits administrators and members of an existing project. Everyone else gets the
// same not-found answer as for a project that does not exist, so ids cannot be probed.
func (actor Actor) RequireProject(ctx context.Context, access ProjectAccess, projectID string) error {
	_, err := actor.ProjectRole(ctx, access, projectID)
	return err
}

// RequireProjectRole admits administrators and members whose role meets minimum.
func (actor Actor) RequireProjectRole(ctx context.Context, access ProjectAccess, projectID string, minimum Role) error {
	role, err := actor.ProjectRole(ctx, access, projectID)
	if err != nil {
		return err
	}
	if !role.Allows(minimum) {
		return Forbidden()
	}
	return nil
}

// RequireDecider refuses a decision by the user who requested it.
func (actor Actor) RequireDecider(requestedBy string) error {
	if requestedBy != "" && requestedBy == actor.UserID {
		return Denied("self_approval")
	}
	return nil
}

// RequireText trims value and requires 1..maximum characters without control characters.
func RequireText(value string, maximum int, code string) (string, error) {
	text, err := OptionalText(value, maximum, code)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", Invalid(code)
	}
	return text, nil
}

func OptionalText(value string, maximum int, code string) (string, error) {
	text := strings.TrimSpace(value)
	if utf8.RuneCountInString(text) > maximum || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return "", Invalid(code)
	}
	return text, nil
}

func RequireName(value, code string) (string, error) {
	return RequireText(value, MaximumNameLength, code)
}

func RequireVersion(version int64) error {
	if version <= 0 {
		return Invalid("version_required")
	}
	return nil
}
