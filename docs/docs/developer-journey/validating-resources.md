---
sidebar_position: 4
---

# Validating Resources

[ADR-0003](../decisions/0003-validation-runs-in-the-schema-first-then-the-webhook.md)
decides where a check lives: in the schema first, then in the admission
webhook, and in a controller only when the resource can heal on its own. This
guide shows how to write schema checks.

## Markers before CEL

Markers are the first choice. They are easy to read, the API server checks
them cheaply, and they produce clear error messages. Use one whenever it fits:

| What you want to check                     | Marker                                            |
| ------------------------------------------ | ------------------------------------------------- |
| A value from a fixed list                  | `Enum`                                            |
| A string is not empty or not too long      | `MinLength`, `MaxLength`                          |
| A string has a certain shape               | `Pattern`, `Format`                               |
| A number is in a range                     | `Minimum`, `Maximum`                              |
| A list is not too long                     | `MinItems`, `MaxItems`                            |
| A map has not too many entries             | `MinProperties`, `MaxProperties`                  |
| Items of a list are unique                 | `+listType=set`                                   |
| Items of a list are unique by a key field  | `+listType=map` with `+listMapKey`                |

Write a CEL rule only when no marker can do the check. A CEL rule is
**simple** when all of these are true:

- It checks how a few fields of the same object relate to each other, for
  example "exactly one of", "not together with" or "required if".
- It loops over a list or map at most once (`all`, `exists`), never one loop
  inside another.
- Every list, map or string it loops over has an upper limit (`MaxItems`,
  `MaxProperties`, `MaxLength`). Without a limit, the API server cannot
  estimate the cost of the rule and may reject the CRD.
- It checks one thing and its `message` tells the user how to fix it.

Anything else is a **complex** rule and belongs in the webhook. If
`make manifests` or the API server rejects a CRD because a rule is too
expensive, add a limit to the field. Do not work around it with a cleverer
rule.

## Good: simple CEL rules

```go
// Exactly one of two fields. No marker can express this.
// +kubebuilder:validation:XValidation:rule="has(self.local) != has(self.proxy)",message="exactly one of spec.local or spec.proxy must be set"

// One loop over a list with limits on the list and its items.
// +kubebuilder:validation:MaxItems=10
// +kubebuilder:validation:items:MaxLength=43
// +kubebuilder:validation:XValidation:rule="self.all(x, isCIDR(x) || isIP(x))",message="All items must be valid IP addresses or CIDR notations"
```

## Anti-pattern: CEL where a marker fits

```go
// Bad: CEL to forbid an empty string.
// +kubebuilder:validation:XValidation:rule="self.contents != ''",message="contents must not be empty"

// Good: a marker does the same.
// +kubebuilder:validation:MinLength=1
```

```go
// Bad: CEL for a fixed list of values.
// +kubebuilder:validation:XValidation:rule="self in ['provider', 'consumer']",message="must be provider or consumer"

// Good: a marker does the same.
// +kubebuilder:validation:Enum=provider;consumer
```

## Anti-pattern: a loop without a limit

```go
// Bad: the map has no upper limit, so the cost of the rule is unknown.
// +kubebuilder:validation:XValidation:rule="self.all(k, size(k) > 0)",message="attribute keys must not be empty"
Attributes map[string]string `json:"attributes,omitempty"`

// Good: add a limit so the cost is known.
// +kubebuilder:validation:MaxProperties=50
// +kubebuilder:validation:XValidation:rule="self.all(k, size(k) > 0)",message="attribute keys must not be empty"
Attributes map[string]string `json:"attributes,omitempty"`
```

## Anti-pattern: a complex rule

This rule checks that every upstream has a unique name and a positive
weight:

```go
// Bad: complex CEL.
// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, b.name == a.name)) && self.all(u, u.weight > 0)",message="upstreams are invalid"
Upstreams []Upstream `json:"upstreams"`
```

It is complex because:

- It has one loop inside another. The cost grows with the square of the list
  length and quickly exceeds the budget.
- It checks two things with one message, so the user cannot tell which one
  failed.
- Markers can already do both checks:

```go
// Good: markers instead of CEL.
// +listType=map
// +listMapKey=name
// +kubebuilder:validation:MaxItems=20
Upstreams []Upstream `json:"upstreams"`

type Upstream struct {
    Name string `json:"name"`
    // +kubebuilder:validation:Minimum=1
    Weight int `json:"weight"`
}
```

## Anti-pattern: parsing strings to compare fields

```go
// Borderline: builds a value from one field and compares it with another.
// +kubebuilder:validation:XValidation:rule="self.type.endsWith('.v' + self.version.split('.')[0])",message="major version in \"version\" must match the version suffix (e.g. \"vN\") in \"type\""
```

Splitting and joining strings to compare fields is hard to read and to
change. Keep such rules rare. Once a rule needs more than this, move the
check to the webhook.
