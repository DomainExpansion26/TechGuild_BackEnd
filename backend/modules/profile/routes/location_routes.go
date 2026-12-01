package routes

import (
	"techguild-backend/middleware"
	profilectl "techguild-backend/modules/profile/controller"

	"github.com/danielgtaylor/huma/v2"
)

func RegisterLocationRoutes(api huma.API, c *profilectl.LocationController) {
	authMw := huma.Middlewares{middleware.AuthMiddlewareHuma(api)}

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-location-countries",
		Method:      "GET",
		Path:        "/v1/locations/countries",
		Tags:        []string{"Common / Settings & Webhooks"},
		Summary:     "[Common] List countries for profile location input",
		Middlewares: authMw,
	}, c.GetCountries)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "search-location-cities",
		Method:      "GET",
		Path:        "/v1/locations/cities",
		Tags:        []string{"Common / Settings & Webhooks"},
		Summary:     "[Common] Search cities within a country",
		Middlewares: authMw,
	}, c.GetCities)
}
