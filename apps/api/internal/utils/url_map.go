package utils

// AuthURLMap defines endpoints for authentication and authorization.
type AuthURLMap struct {
	SendSignupEmailOTP    string
	VerifySignupEmailOTP  string
	CheckUsername         string
	Login                 string
	Logout                string
	Refresh               string
	AdminLogin            string
	ChangePasswordByEmail string
	SuperAdmin            string
}

// UsersURLMap defines endpoints for user resource management.
type UsersURLMap struct {
	GetMe string
}

// URLMap defines the structure for all API endpoints to avoid hardcoding strings.
type URLMap struct {
	Root   string
	Health string
	Auth   AuthURLMap
	Users  UsersURLMap
}

// ApiUrls holds the global configuration for all API endpoints.
// This allows consistent URL usage across the application and tests.
var ApiUrls = URLMap{
	Root:   "/api/v1",
	Health: "/health",
	Auth: AuthURLMap{
		SendSignupEmailOTP:    "/api/v1/auth/signup/email-otp",
		VerifySignupEmailOTP:  "/api/v1/auth/signup/email-otp/verify",
		CheckUsername:         "/api/v1/auth/check_username",
		Login:                 "/api/v1/auth/login",
		Logout:                "/api/v1/auth/logout",
		Refresh:               "/api/v1/auth/refresh",
		AdminLogin:            "/api/v1/auth/admin/login",
		ChangePasswordByEmail: "/api/v1/auth/change_password_by_email",
		// SuperAdmin:            "/api/v1/auth/superadmin",
	},
	Users: UsersURLMap{
		GetMe: "/api/v1/users/me",
	},
}
