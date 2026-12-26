package model

import "regexp"

// idRe: a deck agent id is lowercase letters and digits, and an agent on
// another machine has its machine's tag after an @ (multi-node).
var idRe = regexp.MustCompile(`^[a-z0-9]{1,40}(@[A-Za-z0-9._-]{1,40})?$`)

// ValidID says whether s is shaped like a deck agent id.
func ValidID(s string) bool { return idRe.MatchString(s) }
