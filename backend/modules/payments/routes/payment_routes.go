package routes

import (
	"techguild-backend/middleware"
	paymentsctl "techguild-backend/modules/payments/controller"
	paymentsdto "techguild-backend/modules/payments/dto"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

func RegisterPaymentMethodRoutes(api huma.API, c *paymentsctl.PaymentMethodController) {
	authMw := huma.Middlewares{middleware.AuthMiddlewareHuma(api)}
	bearer := []map[string][]string{{"BearerAuth": {}}}

	// ============================================================
	// Client Payment Methods (money IN)
	// ============================================================

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "list-client-payment-methods",
		Method:      "GET",
		Path:        "/v1/settings/billing/payment-methods",
		Tags:        []string{"Client / Billing & Payments"},
		Summary:     "[Client] List saved client payment methods",
		Middlewares: authMw,
	}, c.ListClientPaymentMethodsHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "add-client-payment-method",
		Method:      "POST",
		Path:        "/v1/settings/billing/payment-methods",
		Tags:        []string{"Client / Billing & Payments"},
		Summary:     "[Client] Add a client payment method",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: paymentsdto.AddClientPaymentMethodRequest{
						Provider:         "razorpay",
						ProviderMethodID: "pm_NqX8kL2mZ4vB1c",
						Type:             "card",
						Last4:            utils.Ptr("4242"),
						Brand:            utils.Ptr("visa"),
						ExpMonth:         utils.Ptr(12),
						ExpYear:          utils.Ptr(2028),
						SetPrimary:       true,
					},
				},
			},
		},
	}, c.AddClientPaymentMethodHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "set-primary-client-payment-method",
		Method:      "PATCH",
		Path:        "/v1/settings/billing/payment-methods/{id}/primary",
		Tags:        []string{"Client / Billing & Payments"},
		Summary:     "[Client] Set a payment method as primary",
		Middlewares: authMw,
	}, c.SetPrimaryClientPaymentMethodHandler)

	huma.Register(api, huma.Operation{
		Security:    bearer,
		OperationID: "delete-client-payment-method",
		Method:      "DELETE",
		Path:        "/v1/settings/billing/payment-methods/{id}",
		Tags:        []string{"Client / Billing & Payments"},
		Summary:     "[Client] Delete a saved payment method",
		Middlewares: authMw,
	}, c.DeleteClientPaymentMethodHandler)
}
