package routes

import (
	"techguild-backend/middleware"
	profilectl "techguild-backend/modules/profile/controller"
	profiledto "techguild-backend/modules/profile/dto"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

const maxIndividualCreateBodyBytes = 2*utils.MaxUploadBytes + 1024*1024

func RegisterProfileRoutes(api huma.API, c *profilectl.ProfileController) {
	authMw := huma.Middlewares{middleware.AuthMiddlewareHuma(api)}

	// Public — slug availability check (static route, stays under /v1/profile/)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{},
		OperationID: "check-slug",
		Method:      "GET",
		Path:        "/v1/profile/check-slug",
		Tags:        []string{"Common / Settings & Webhooks"},
		Summary:     "[Common] Check slug availability",
	}, c.CheckSlugHandler)

	// Public — profile lookup by slug, moved to its own /v1/u/* namespace
	// so user-generated slugs can never collide with static /v1/profile/*
	// routes (e.g. individual, agency, client, avatar, logo, etc.)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{},
		OperationID: "get-public-profile",
		Method:      "GET",
		Path:        "/v1/u/{slug}",
		Tags:        []string{"Common / Settings & Webhooks"},
		Summary:     "[Common] Get public profile by slug",
	}, c.GetPublicProfileHandler)

	// Protected
	huma.Register(api, huma.Operation{
		Security:     []map[string][]string{{"BearerAuth": {}}},
		OperationID:  "upload-resume",
		Method:       "POST",
		Path:         "/v1/profile/upload-resume",
		Tags:         []string{"Freelancer / Profile & Verification"},
		Summary:      "[Freelancer] Upload resume (PDF)",
		Description:  "Uploads a resume as `multipart/form-data` with a single required `resume` file field. Accepted content type: PDF (application/pdf). Maximum file size: 2 MiB.",
		MaxBodyBytes: utils.MaxUploadBytes,
		Middlewares:  authMw}, c.UploadResumeHandler)

	huma.Register(api, huma.Operation{
		Security:     []map[string][]string{{"BearerAuth": {}}},
		OperationID:  "upload-avatar",
		Method:       "POST",
		Path:         "/v1/profile/avatar",
		Tags:         []string{"Common / Profile & Verification"},
		Summary:      "[Common] Upload avatar",
		Description:  "Uploads an avatar as `multipart/form-data` with a single required `avatar` file field. Accepted content types: image/jpeg, image/png, image/webp. Maximum file size: 2 MiB.",
		MaxBodyBytes: utils.MaxUploadBytes,
		Middlewares:  authMw}, c.UploadAvatarHandler)

	huma.Register(api, huma.Operation{
		Security:     []map[string][]string{{"BearerAuth": {}}},
		OperationID:  "upload-cover",
		Method:       "POST",
		Path:         "/v1/profile/cover",
		Tags:         []string{"Common / Profile & Verification"},
		Summary:      "[Common] Upload cover",
		Description:  "Uploads a cover image as `multipart/form-data` with a single required `cover` file field. Accepted content types: image/jpeg, image/png, image/webp. Maximum file size: 2 MiB.",
		MaxBodyBytes: utils.MaxUploadBytes,
		Middlewares:  authMw}, c.UploadCoverHandler)

	huma.Register(api, huma.Operation{
		Security:     []map[string][]string{{"BearerAuth": {}}},
		OperationID:  "upload-logo",
		Method:       "POST",
		Path:         "/v1/profile/logo",
		Tags:         []string{"Common / Profile & Verification"},
		Summary:      "[Common] Upload logo",
		Description:  "Uploads a logo as `multipart/form-data` with a single required `logo` file field. Accepted content types: image/jpeg, image/png, image/webp. Maximum file size: 2 MiB.",
		MaxBodyBytes: utils.MaxUploadBytes,
		Middlewares:  authMw}, c.UploadLogoHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-avatar",
		Method:      "DELETE",
		Path:        "/v1/profile/avatar",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Delete avatar",
		Middlewares: authMw}, c.DeleteAvatarHandler)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-cover",
		Method:      "DELETE",
		Path:        "/v1/profile/cover",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Delete cover",
		Middlewares: authMw}, c.DeleteCoverHandler)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-logo",
		Method:      "DELETE",
		Path:        "/v1/profile/logo",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Delete logo",
		Middlewares: authMw}, c.DeleteLogoHandler)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "delete-resume",
		Method:      "DELETE",
		Path:        "/v1/profile/resume",
		Tags:        []string{"Freelancer / Profile & Verification"},
		Summary:     "[Freelancer] Delete resume",
		Middlewares: authMw}, c.DeleteResumeHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-my-profile",
		Method:      "GET",
		Path:        "/v1/profile",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Get my profile",
		Middlewares: authMw}, c.GetMyProfileHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-profile-slug",
		Method:      "PATCH",
		Path:        "/v1/profile/slug",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Update public profile slug",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.UpdateSlugRequest{
						Slug: "fujel-patel",
					},
				},
			},
		},
	}, c.UpdateSlugHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "get-user-points",
		Method:      "GET",
		Path:        "/v1/profile/points",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Get user points",
		Middlewares: authMw}, c.GetUserPointsHandler)
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "export-profile",
		Method:      "POST",
		Path:        "/v1/profile/export",
		Tags:        []string{"Common / Profile & Verification"},
		Summary:     "[Common] Export profile data",
		Description: "No request body is required; only the path and Bearer authentication are used.",
		Middlewares: authMw}, c.ExportProfileHandler)

	// huma.Register(api, huma.Operation{
	// 	Security:    []map[string][]string{{"BearerAuth": {}}},
	// 	OperationID: "create-profile-deprecated",
	// 	Method:      "POST",
	// 	Path:        "/v1/profile",
	// 	Tags:        []string{"Profile"},
	// 	Summary:     "Deprecated: use POST /v1/profile/{type} instead",
	// 	Deprecated:  true,
	// 	Middlewares: authMw,
	// }, c.DeprecatedProfileCreateHandler)

	huma.Register(api, huma.Operation{
		Security:     []map[string][]string{{"BearerAuth": {}}},
		OperationID:  "create-individual-profile",
		Method:       "POST",
		Path:         "/v1/profile/individual",
		Tags:         []string{"Freelancer / Profile & Verification"},
		Summary:      "[Freelancer] Create individual profile",
		Description:  "Creates a freelancer profile from a JSON body. Avatar and resume files are uploaded beforehand via POST /v1/profile/avatar and /v1/profile/upload-resume; their Cloudinary URLs are sent as `avatar_url`/`resume_url` (`resume_url` is required).",
		MaxBodyBytes: maxIndividualCreateBodyBytes,
		Middlewares:  authMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.CreateIndividualProfileRequest{
						Country:           utils.Ptr("India"),
						City:              utils.Ptr("Bengaluru"),
						TimeZone:          utils.Ptr("Asia/Kolkata"),
						Headline:          utils.Ptr("Lead Backend Engineer"),
						Bio:               utils.Ptr("Backend engineer with 8 years building Go services for fintech and logistics."),
						ExperienceLevel:   utils.Ptr("senior"),
						Availability:      utils.Ptr("full-time"),
						Skills:            utils.Ptr([]string{"Go", "React", "PostgreSQL"}),
						ToolsTechnologies: utils.Ptr([]string{"Docker", "Kubernetes", "Git"}),
						ServiceCategories: utils.Ptr([]string{"Web Development", "Backend Development"}),
						PortfolioURL:      utils.Ptr("https://cdn.techguild.in/portfolio/ananya-iyer"),
						GithubURL:         utils.Ptr("https://github.com/ananya-iyer"),
						LinkedinURL:       "https://linkedin.com/in/ananya-iyer",
						ResumeURL:         "https://cdn.techguild.in/resumes/ananya-iyer.pdf",
						DateOfBirth:       utils.Ptr("1990-01-15"),
						Gender:            utils.Ptr("female"),
						AvatarURL:         utils.Ptr("https://cdn.techguild.in/avatars/ananya-iyer.png"),
						CoverURL:          utils.Ptr("https://cdn.techguild.in/covers/ananya-iyer.png"),
						HoursPerWeek:      utils.Ptr(40),
						PreferredLanguage: utils.Ptr("en"),
						Phone:             utils.Ptr("+919812345678"),
						TermsConfirmed:    utils.Ptr(true),
					},
				},
			},
		},
	}, c.CreateIndividualProfileHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-agency-profile",
		Method:      "POST",
		Path:        "/v1/profile/agency",
		Tags:        []string{"Agency / Profile & Party"},
		Summary:     "[Agency] Create agency profile",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.CreateAgencyProfileRequest{
						AgencyName:      "Cygnet Software Solutions Pvt Ltd",
						LogoURL:         utils.Ptr("https://cdn.techguild.in/logos/cygnet.png"),
						Description:     utils.Ptr("Pune-based product engineering agency for fintech and logistics clients."),
						WebsiteURL:      utils.Ptr("https://cygnetsolutions.in"),
						ServicesOffered: utils.Ptr([]string{"Web Development", "Mobile App Development", "Cloud & DevOps"}),
						Industries:      utils.Ptr([]string{"Fintech", "Logistics", "E-commerce"}),
						TeamSize:        utils.Ptr("50-200"),
						Phone:           utils.Ptr("+919820012345"),
						ContactName:     utils.Ptr("Rohan Mehta"),
						Country:         utils.Ptr("India"),
						City:            utils.Ptr("Pune"),
						TimeZone:        utils.Ptr("Asia/Kolkata"),
					},
				},
			},
		},
	}, c.CreateAgencyProfileHandler)

	// client profile creation
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "create-client-profile",
		Method:      "POST",
		Path:        "/v1/profile/client",
		Tags:        []string{"Client / Profile & Verification"},
		Summary:     "[Client] Create client profile",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.CreateClientProfileRequest{
						CompanyName:  "Sundaram Logistics Pvt Ltd",
						LogoURL:      utils.Ptr("https://cdn.techguild.in/logos/sundaram.png"),
						Industry:     utils.Ptr("logistics"),
						WebsiteURL:   utils.Ptr("https://sundaramlogistics.in"),
						ProjectTypes: utils.Ptr([]string{"Web Development", "Mobile App"}),
						BudgetRange:  utils.Ptr("INR 5,00,000 - 20,00,000"),
						TeamSize:     utils.Ptr("50-200"),
						Phone:        utils.Ptr("+919833012345"),
						Country:      utils.Ptr("India"),
						City:         utils.Ptr("Mumbai"),
						TimeZone:     utils.Ptr("Asia/Kolkata"),
					},
				},
			},
		},
	}, c.CreateClientProfileHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-individual-profile",
		Method:      "PATCH",
		Path:        "/v1/profile/individual",
		Tags:        []string{"Freelancer / Profile & Verification"},
		Summary:     "[Freelancer] Update individual profile",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: false, // false only when EVERY body field is optional
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.UpdateIndividualProfileRequest{
						City:         utils.Ptr("Pune"),
						Headline:     utils.Ptr("Lead Backend Engineer"),
						Availability: utils.Ptr("full-time"),
						Skills:       utils.Ptr([]string{"Go", "PostgreSQL", "Kubernetes"}),
					},
				},
			},
		},
	}, c.UpdateIndividualProfileHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-agency-profile",
		Method:      "PATCH",
		Path:        "/v1/profile/agency",
		Tags:        []string{"Agency / Profile & Party"},
		Summary:     "[Agency] Update agency profile",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: false, // false only when EVERY body field is optional
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.UpdateAgencyProfileRequest{
						TeamSize:        utils.Ptr("200+"),
						ServicesOffered: utils.Ptr([]string{"Web Development", "Cloud & DevOps"}),
						Description:     utils.Ptr("Expanded to 240 engineers across Pune and Hyderabad."),
					},
				},
			},
		},
	}, c.UpdateAgencyProfileHandler)

	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "update-client-profile",
		Method:      "PATCH",
		Path:        "/v1/profile/client",
		Tags:        []string{"Client / Profile & Verification"},
		Summary:     "[Client] Update client profile",
		Middlewares: authMw,
		RequestBody: &huma.RequestBody{
			Required: false, // false only when EVERY body field is optional
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: profiledto.UpdateClientProfileRequest{
						BudgetRange:  utils.Ptr("INR 10,00,000 - 35,00,000"),
						ProjectTypes: utils.Ptr([]string{"Web Development", "Data & Analytics"}),
					},
				},
			},
		},
	}, c.UpdateClientProfileHandler)
}
