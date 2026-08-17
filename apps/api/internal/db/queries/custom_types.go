package queries

// GetUserByFakeIDRow aliases User
type GetUserByFakeIDRow = User

// Additional struct types referenced in handlers and services
type UserWithPlaces struct {
	GetUserByFakeIDRow
	CountryName string          `json:"country_name"`
	StateName   string          `json:"state_name"`
	CityName    string          `json:"city_name"`
	Roles       CachedUserRoles `json:"roles"`
}

type CachedUserRoles struct {
	Roles     []GetUserRolesRow `json:"roles"`
	RolesCode []string          `json:"roles_code"`
}
