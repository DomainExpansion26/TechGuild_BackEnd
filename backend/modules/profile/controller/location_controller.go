package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	profiledto "techguild-backend/modules/profile/dto"
	profilesvc "techguild-backend/modules/profile/service"

	"techguild-backend/config"

	"github.com/danielgtaylor/huma/v2"
)

type LocationController struct {
	locationService *profilesvc.LocationService
}

func NewLocationController(cfg *config.Config) *LocationController {
	return &LocationController{locationService: profilesvc.NewLocationService(cfg)}
}

func (c *LocationController) GetCountries(ctx context.Context, _ *profiledto.LocationCountriesInput) (*profiledto.LocationCountriesOutput, error) {
	countries, err := c.locationService.Countries(ctx)
	if err != nil {
		if errors.Is(err, apperrors.ErrLocationProviderNotConfigured) {
			return nil, huma.Error503ServiceUnavailable(err.Error())
		}
		return nil, huma.Error502BadGateway("Location provider request failed")
	}
	return &profiledto.LocationCountriesOutput{
		Body: profiledto.LocationCountriesResponse{Countries: countries},
	}, nil
}

func (c *LocationController) GetCities(ctx context.Context, input *profiledto.LocationCitiesInput) (*profiledto.LocationCitiesOutput, error) {
	cities, err := c.locationService.Cities(ctx, input.CountryCode, input.Query, input.Limit)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidLocationQuery) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, apperrors.ErrLocationProviderNotConfigured) {
			return nil, huma.Error503ServiceUnavailable(err.Error())
		}
		return nil, huma.Error502BadGateway("Location provider request failed")
	}
	return &profiledto.LocationCitiesOutput{
		Body: profiledto.LocationCitiesResponse{Cities: cities},
	}, nil
}
