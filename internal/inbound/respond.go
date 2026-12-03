package inbound

import (
	"errors"
	"net/http"
)

type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Problem struct {
	Status int
	Code   string
	Detail string
	Errors []FieldError
}

func (p *Problem) Error() string { return p.Code }

type List[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type Page struct {
	Limit  int
	Cursor string
}

var errStub = errors.New("not implemented")

func WriteJSON(http.ResponseWriter, int, any) error      { return errStub }
func DecodeJSON(*http.Request, any) error                { return errStub }
func NewList[T any]([]T, string) List[T]                 { return List[T]{} }
func EncodeCursor[T any](T) (string, error)              { return "", errStub }
func DecodeCursor[T any](string) (position T, err error) { return position, errStub }
func PageRequest(*http.Request, ...string) (Page, error) { return Page{}, errStub }
