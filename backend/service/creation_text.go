package service

import "errors"

const (
	CreationNameLimit        = 60
	CreationDescriptionLimit = 500
)

func ValidateCreationText(kind, name, description string) error {
	switch {
	case name == "":
		return errors.New(kind + " name is required")
	case len(name) > CreationNameLimit:
		return errors.New(kind + " name is too long")
	case len(description) > CreationDescriptionLimit:
		return errors.New(kind + " description is too long")
	default:
		return nil
	}
}
