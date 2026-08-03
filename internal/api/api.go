// Package api exposes the wallet service over HTTP with Fiber.
package api

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/vnay92/sameseed/internal/wallet"
)

type Handler struct {
	svc *wallet.Service
}

func New(svc *wallet.Service) *Handler {
	return &Handler{svc: svc}
}

// Register mounts all wallet routes on the app.
func (h *Handler) Register(app *fiber.App) {
	app.Post("/accounts", h.createAccount)
	app.Get("/accounts/:id", h.getAccount)
	app.Post("/accounts/:id/credit", h.credit)
	app.Post("/accounts/:id/debit", h.debit)
	app.Post("/transactions/:id/refund", h.refund)
}

type amountRequest struct {
	Amount int64 `json:"amount"` // paise
}

func (h *Handler) createAccount(c *fiber.Ctx) error {
	acc, err := h.svc.CreateAccount(c.Context())
	if err != nil {
		return fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(acc)
}

func (h *Handler) getAccount(c *fiber.Ctx) error {
	acc, err := h.svc.GetAccount(c.Context(), param(c, "id"))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(acc)
}

func (h *Handler) credit(c *fiber.Ctx) error {
	var req amountRequest
	if err := c.BodyParser(&req); err != nil {
		return badRequest(c, "invalid JSON body")
	}
	txn, err := h.svc.Credit(c.Context(), param(c, "id"), req.Amount, idempotencyKey(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(txn)
}

func (h *Handler) debit(c *fiber.Ctx) error {
	var req amountRequest
	if err := c.BodyParser(&req); err != nil {
		return badRequest(c, "invalid JSON body")
	}
	txn, err := h.svc.Debit(c.Context(), param(c, "id"), req.Amount, idempotencyKey(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(txn)
}

func (h *Handler) refund(c *fiber.Ctx) error {
	txn, err := h.svc.Refund(c.Context(), param(c, "id"), idempotencyKey(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(txn)
}

// Fiber hands out zero-copy strings backed by reusable buffers; clone
// anything that outlives the handler.
func param(c *fiber.Ctx, name string) string {
	return strings.Clone(c.Params(name))
}

func idempotencyKey(c *fiber.Ctx) string {
	return strings.Clone(c.Get("Idempotency-Key"))
}

func badRequest(c *fiber.Ctx, msg string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

// fail maps wallet business errors onto HTTP status codes.
func fail(c *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	switch {
	case errors.Is(err, wallet.ErrAccountNotFound), errors.Is(err, wallet.ErrTxnNotFound):
		status = fiber.StatusNotFound
	case errors.Is(err, wallet.ErrInvalidAmount):
		status = fiber.StatusBadRequest
	case errors.Is(err, wallet.ErrInsufficientFunds), errors.Is(err, wallet.ErrNotRefundable):
		status = fiber.StatusUnprocessableEntity
	case errors.Is(err, wallet.ErrAlreadyRefunded):
		status = fiber.StatusConflict
	}
	return c.Status(status).JSON(fiber.Map{"error": err.Error()})
}
