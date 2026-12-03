package outlet

import (
	"errors"
	"net/http"

	"github.com/lawnect/meerkat/internal/control"
)

type categoryRequest struct {
	Name string `json:"name"`
}

func (s *Store) categoryOK(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, control.ErrInvalidCategoryName):
		fail(w, r, 400, "invalid_category_name")
	case errors.Is(err, control.ErrCategoryNotFound):
		fail(w, r, 404, "category_not_found")
	case errors.Is(err, control.ErrCategoryExists):
		fail(w, r, 409, "category_name_taken")
	case errors.Is(err, control.ErrTooManyCategories):
		fail(w, r, 409, "too_many_categories")
	case err != nil:
		fail(w, r, 503, "persistence_failed")
	default:
		return true
	}
	return false
}

// createCategory adds an empty folder for Connectors.
func (s *Store) createCategory(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r) {
		return
	}
	if s.control == nil {
		fail(w, r, 503, "control_database_unavailable")
		return
	}
	var req categoryRequest
	if !decode(w, r, &req, "name") {
		return
	}
	category, err := s.control.CreateConnectorCategory(r.Context(), req.Name)
	if !s.categoryOK(w, r, err) {
		return
	}
	s.audited(r, "connector.category_create", "connector_category", category.ID, map[string]any{"name": category.Name})
	reply(w, 201, category)
}

func (s *Store) renameCategory(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r) {
		return
	}
	if s.control == nil {
		fail(w, r, 503, "control_database_unavailable")
		return
	}
	var req categoryRequest
	if !decode(w, r, &req, "name") {
		return
	}
	category, err := s.control.RenameConnectorCategory(r.Context(), r.PathValue("id"), req.Name)
	if !s.categoryOK(w, r, err) {
		return
	}
	s.audited(r, "connector.category_rename", "connector_category", category.ID, map[string]any{"name": category.Name})
	reply(w, 200, category)
}

// deleteCategory removes a folder. Its Connectors stay, uncategorized.
func (s *Store) deleteCategory(w http.ResponseWriter, r *http.Request) {
	if !s.admin(w, r) {
		return
	}
	if s.control == nil {
		fail(w, r, 503, "control_database_unavailable")
		return
	}
	category, err := s.control.DeleteConnectorCategory(r.Context(), r.PathValue("id"))
	if !s.categoryOK(w, r, err) {
		return
	}
	s.audited(r, "connector.category_delete", "connector_category", category.ID, map[string]any{"name": category.Name})
	reply(w, 200, map[string]string{"id": category.ID})
}
