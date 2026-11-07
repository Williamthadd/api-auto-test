package domain

import (
	"fmt"
	"strings"
)

// Variable is an environment variable as returned by the API. Secret values
// are write-only: Value is omitted and HasValue reports that one is stored.
type Variable struct {
	Key      string  `json:"key"`
	Value    *string `json:"value,omitempty"`
	IsSecret bool    `json:"isSecret"`
	HasValue bool    `json:"hasValue,omitempty"`
}

// Environment is a named set of variables.
type Environment struct {
	ID        uint64     `json:"id"`
	Name      string     `json:"name"`
	Variables []Variable `json:"variables"`
	Timestamps
}

// VariableInput sets one variable. For a secret, a nil Value keeps the stored
// secret (it must already exist).
type VariableInput struct {
	Key      string  `json:"key"`
	Value    *string `json:"value"`
	IsSecret bool    `json:"isSecret"`
}

// EnvironmentInput replaces an environment's name and full variable list.
type EnvironmentInput struct {
	Name      string          `json:"name"`
	Variables []VariableInput `json:"variables"`
}

// Validate checks the input. Whether a secret without a value may keep an
// existing one is decided by the service, which knows the stored state.
func (e *EnvironmentInput) Validate() error {
	var v Validator
	e.Name = strings.TrimSpace(e.Name)
	ValidateName(&v, "name", e.Name)
	if len(e.Variables) > MaxVariables {
		v.Addf("variables", "must have at most %d entries", MaxVariables)
		return v.Err()
	}
	seen := map[string]bool{}
	for i, in := range e.Variables {
		p := fmt.Sprintf("variables[%d]", i)
		ValidateVariableKey(&v, p+".key", in.Key)
		if seen[in.Key] {
			v.Addf(p+".key", "duplicate key %q", in.Key)
		}
		seen[in.Key] = true
		if in.Value == nil {
			if !in.IsSecret {
				v.Addf(p+".value", "is required for non-secret variables")
			}
			continue
		}
		limit := MaxVariableBytes
		if in.IsSecret {
			limit = MaxSecretValueBytes
		}
		v.Check(len(*in.Value) <= limit, p+".value", fmt.Sprintf("must be at most %d bytes", limit))
	}
	return v.Err()
}

// ValidateVariableKey checks a variable name usable as {{key}}. Names starting
// with $ are reserved for built-ins ({{$uuid}}, {{$data.x}}, ...).
func ValidateVariableKey(v *Validator, field, key string) {
	v.Check(IdentifierRe.MatchString(key), field, "must start with a letter or _ and contain only letters, digits, _ or - (max 64)")
}
