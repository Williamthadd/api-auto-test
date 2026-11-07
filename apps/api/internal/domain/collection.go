package domain

import "strings"

// MaxCollectionDepth bounds folder nesting.
const MaxCollectionDepth = 16

// CollectionSpec is the editable part of a collection (folder).
type CollectionSpec struct {
	Name string `json:"name"`
	// AuthProfileID is inherited by children; nil means inherit from the parent.
	AuthProfileID *uint64 `json:"authProfileId"`
	// HooksScript is inherited by requests without their own script.
	HooksScript *string `json:"hooksScript"`
}

// Collection is a stored collection; ParentID nil means a root collection.
type Collection struct {
	ID        uint64  `json:"id"`
	ParentID  *uint64 `json:"parentId"`
	SortOrder int32   `json:"sortOrder"`
	CollectionSpec
	Timestamps
}

// Normalize trims the name and drops empty scripts.
func (c *CollectionSpec) Normalize() {
	c.Name = strings.TrimSpace(c.Name)
	if c.HooksScript != nil && strings.TrimSpace(*c.HooksScript) == "" {
		c.HooksScript = nil
	}
}

// Validate checks a normalized collection spec.
func (c *CollectionSpec) Validate(lim Limits) error {
	var v Validator
	ValidateName(&v, "name", c.Name)
	ValidateScript(&v, "hooksScript", c.HooksScript, lim)
	return v.Err()
}

// CollectionTree is the flat listing the UI turns into a tree.
type CollectionTree struct {
	Collections []Collection     `json:"collections"`
	Requests    []RequestSummary `json:"requests"`
}

// Move is a drag-and-drop target: new parent (collections) or collection
// (requests) and 0-based position among its siblings.
type Move struct {
	ParentID     *uint64 `json:"parentId"`
	CollectionID uint64  `json:"collectionId"`
	Position     int     `json:"position"`
}
