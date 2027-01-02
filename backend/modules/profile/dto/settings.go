package dto

import "time"

type GetAccountSettingsInput struct{}

type GetAccountSettingsOutput struct {
	Body GetAccountSettingsResponse
}

type GetAccountSettingsResponse struct {
	Email         string `json:"email" example:"aarav.sharma@example.in"`
	EmailVerified bool   `json:"email_verified" example:"true"`
	HasPassword   bool   `json:"has_password" example:"true" doc:"False for OAuth-only accounts; sensitive actions then skip password re-auth."`
}

type GetPrivacySettingsInput struct{}

type GetPrivacySettingsOutput struct {
	Body GetPrivacySettingsResponse `json:"body" example:"{\"profile_visibility\":\"public\"}"`
}

type GetPrivacySettingsResponse struct {
	ProfileVisibility           string `json:"profile_visibility" required:"true" enum:"public,private" example:"public"`
	ShowEarnings                bool   `json:"show_earnings" example:"true"`
	ShowReviewCount             bool   `json:"show_review_count" example:"true"`
	ShowCompanyDetails          bool   `json:"show_company_details" example:"true"`
	ShowProjectHistory          bool   `json:"show_project_history" example:"true"`
	FinancialDataVisibility     bool   `json:"financial_data_visibility" example:"true"`
	ShowOnlineStatus            bool   `json:"show_online_status" example:"true"`
	AppearInSearch              bool   `json:"appear_in_search" example:"true"`
	AnalyticsUsageData          bool   `json:"analytics_usage_data" example:"true"`
	PersonalisedRecommendations bool   `json:"personalised_recommendations" example:"true"`
}

type GetBillingSettingsInput struct{}

type GetBillingSettingsOutput struct {
	Body GetBillingSettingsResponse `json:"body"`
}

type GetBillingSettingsResponse struct {
	PayoutMethod   string `json:"payout_method" required:"true" enum:"paypal,bank_transfer" example:"paypal"`
	PayoutSchedule string `json:"payout_schedule" required:"true" enum:"weekly,monthly" example:"weekly"`
}

type UpdatePayoutMethodInput struct {
	Body UpdatePayoutMethodRequest `json:"body"`
}

type UpdatePayoutMethodRequest struct {
	PayoutMethod string `json:"payout_method" required:"true" enum:"paypal,bank_transfer" example:"paypal"`
}

type UpdatePayoutMethodOutput struct {
	Body SettingsUpdateResponse `json:"body"`
}

type UpdatePayoutScheduleInput struct {
	Body UpdatePayoutScheduleRequest `json:"body"`
}

type UpdatePayoutScheduleRequest struct {
	PayoutSchedule string `json:"payout_schedule" required:"true" enum:"weekly,monthly" example:"weekly"`
}

type UpdatePayoutScheduleOutput struct {
	Body SettingsUpdateResponse `json:"body"`
}

type GetNotificationsInput struct{}

type GetNotificationsOutput struct {
	Body GetNotificationsResponse `json:"body"`
}

type GetNotificationsResponse struct {
	NewProjectInvites   NotificationPreference `json:"new_project_invites"`
	ProposalAccepted    NotificationPreference `json:"proposal_accepted"`
	ProjectMilestones   NotificationPreference `json:"project_milestones"`
	ContractSigned      NotificationPreference `json:"contract_signed"`
	NewMessages         NotificationPreference `json:"new_messages"`
	MessageMentions     NotificationPreference `json:"message_mentions"`
	PaymentReceived     NotificationPreference `json:"payment_received"`
	InvoiceReminders    NotificationPreference `json:"invoice_reminders"`
	PayoutStatusUpdates NotificationPreference `json:"payout_status_updates"`
	NewReviewReceived   NotificationPreference `json:"new_review_received"`
	TrustPointsUpdates  NotificationPreference `json:"trust_points_updates"`
	ProductUpdatesTips  NotificationPreference `json:"product_updates_tips"`
	WeeklyDigest        NotificationPreference `json:"weekly_digest"`
}

type NotificationPreference struct {
	Email bool `json:"email"`
	Push  bool `json:"push"`
}

type NotificationPreferencePatch struct {
	Email *bool `json:"email,omitempty" example:"true"`
	Push  *bool `json:"push,omitempty" example:"true"`
}

type DeactivateAccountInput struct {
	Body DeactivateAccountRequest
}

type DeactivateAccountRequest struct {
	Password     string `json:"password,omitempty" maxLength:"72" example:"Pune@2026x" doc:"Required for password accounts; omit for OAuth-only accounts."`
	Confirmation bool   `json:"confirmation" required:"true" example:"true"`
}

type DeactivateAccountOutput struct {
	Body SettingsUpdateResponse
}

type DeleteAccountRequest struct {
	Password string `json:"password,omitempty" maxLength:"72" example:"Pune@2026x" doc:"Required for password accounts; omit for OAuth-only accounts."`
}

type DeleteAccountInput struct {
	Body DeleteAccountRequest
}

type DeleteAccountOutput struct {
	Body SettingsUpdateResponse
}

type GetSessionsInput struct{}

type GetSessionsOutput struct {
	Body GetSessionsResponse `json:"body"`
}

type GetSessionsResponse struct {
	Sessions []SessionResponse `json:"sessions"`
}

type SessionResponse struct {
	ID           string    `json:"id"`
	Device       string    `json:"device"`
	IPAddress    string    `json:"ip_address"`
	UserAgent    string    `json:"user_agent"`
	LastActiveAt time.Time `json:"last_active_at"`
	CreatedAt    time.Time `json:"created_at"`
	IsCurrent    bool      `json:"is_current"`
}

type RevokeSessionInput struct {
	ID string `path:"id" format:"uuid"`
}

type RevokeSessionOutput struct {
	Body SettingsUpdateResponse
}

type SignOtherSessionsInput struct{}

type SignOtherSessionsOutput struct {
	Body SettingsUpdateResponse
}

type UpdateAccountRequest struct {
	Password        string `json:"password" required:"true" minLength:"1" maxLength:"72" example:"Pune@2026x"` // For verification if changing email/password
	NewPassword     string `json:"new_password" required:"true" minLength:"8" maxLength:"72" example:"Hyderabad@2026z"`
	ConfirmPassword string `json:"confirm_password" required:"true" minLength:"8" maxLength:"72" example:"Hyderabad@2026z"`
}

type UpdateNotificationsRequest struct {
	NewProjectInvites   *NotificationPreferencePatch `json:"new_project_invites,omitempty"`
	ProposalAccepted    *NotificationPreferencePatch `json:"proposal_accepted,omitempty"`
	ProjectMilestones   *NotificationPreferencePatch `json:"project_milestones,omitempty"`
	ContractSigned      *NotificationPreferencePatch `json:"contract_signed,omitempty"`
	NewMessages         *NotificationPreferencePatch `json:"new_messages,omitempty"`
	MessageMentions     *NotificationPreferencePatch `json:"message_mentions,omitempty"`
	PaymentReceived     *NotificationPreferencePatch `json:"payment_received,omitempty"`
	InvoiceReminders    *NotificationPreferencePatch `json:"invoice_reminders,omitempty"`
	PayoutStatusUpdates *NotificationPreferencePatch `json:"payout_status_updates,omitempty"`
	NewReviewReceived   *NotificationPreferencePatch `json:"new_review_received,omitempty"`
	TrustPointsUpdates  *NotificationPreferencePatch `json:"trust_points_updates,omitempty"`
	ProductUpdatesTips  *NotificationPreferencePatch `json:"product_updates_tips,omitempty"`
	WeeklyDigest        *NotificationPreferencePatch `json:"weekly_digest,omitempty"`
}

type UpdatePrivacyRequest struct {
	ProfileVisibility           string `json:"profile_visibility,omitempty" enum:"public,private" example:"public"`
	ShowEarnings                *bool  `json:"show_earnings,omitempty" example:"true"`
	ShowReviewCount             *bool  `json:"show_review_count,omitempty" example:"true"`
	ShowCompanyDetails          *bool  `json:"show_company_details,omitempty" example:"true"`
	ShowProjectHistory          *bool  `json:"show_project_history,omitempty" example:"true"`
	FinancialDataVisibility     *bool  `json:"financial_data_visibility,omitempty" example:"true"`
	ShowOnlineStatus            *bool  `json:"show_online_status,omitempty" example:"true"`
	AppearInSearch              *bool  `json:"appear_in_search,omitempty" example:"true"`
	AnalyticsUsageData          *bool  `json:"analytics_usage_data,omitempty" example:"true"`
	PersonalisedRecommendations *bool  `json:"personalised_recommendations,omitempty" example:"true"`
}

type RequestEmailChangeRequest struct {
	OldEmail string `json:"old_email" required:"true" minLength:"3" maxLength:"254" pattern:"^ *[a-zA-Z0-9]([a-zA-Z0-9._+-]*[a-zA-Z0-9])?@([a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?[.])+[a-zA-Z]{2,} *$" example:"aarav.sharma@example.in"`
	NewEmail string `json:"new_email" required:"true" minLength:"3" maxLength:"254" pattern:"^ *[a-zA-Z0-9]([a-zA-Z0-9._+-]*[a-zA-Z0-9])?@([a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?[.])+[a-zA-Z]{2,} *$" example:"aarav.sharma@newdomain.in"`
}

type RequestEmailChangeInput struct {
	Body RequestEmailChangeRequest
}

type RequestEmailChangeOutput struct {
	Body SettingsUpdateResponse
}

type VerifyEmailChangeInput struct {
	Token string `query:"token" required:"true" minLength:"10" maxLength:"4096" doc:"Email change verification token"`
}

type VerifyEmailChangeOutput struct {
	Body SettingsUpdateResponse
}

type ExportPrivacyDataInput struct{}

type ExportPrivacyDataOutput struct {
	Body PrivacyExportResponse
}

type PrivacyExportResponse struct {
	Message     string                 `json:"message,omitempty" example:"Data export generated successfully"`
	ExportedAt  string                 `json:"exported_at"`
	User        map[string]interface{} `json:"user"`
	Profile     map[string]interface{} `json:"profile,omitempty"`
	Preferences map[string]interface{} `json:"preferences,omitempty"`
}

type SettingsUpdateResponse struct {
	Message string `json:"message" example:"settings updated successfully"`
}

type UpdateAccountSettingsInput struct {
	Body UpdateAccountRequest
}

type UpdateAccountSettingsOutput struct {
	Body SettingsUpdateResponse
}

type UpdateNotificationsInput struct {
	Body UpdateNotificationsRequest
}

type UpdateNotificationsOutput struct {
	Body SettingsUpdateResponse
}

type UpdatePrivacyInput struct {
	Body UpdatePrivacyRequest
}

type UpdatePrivacyOutput struct {
	Body SettingsUpdateResponse
}
