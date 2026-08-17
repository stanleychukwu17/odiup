package db

const (
	// -- Modules --
	ModuleAdmin = "admin" // Represents the administration module of the system
	ModuleUsers = "users" // Represents the users module of the system
	ModuleFiles = "files" // Represents the files module of the system

	// -- Actions --
	ActionUpdateUser             = "update_user"               // Action for updating a user's general profile
	ActionDeleteUserAccount      = "delete_user_account"       // Action for soft deleting a user's account
	ActionUpdateUserRoles        = "update_user_roles"         // Action for updating a user's roles
	ActionUpdateUserPhoneNumbers = "update_user_phone_numbers" // Action for updating a user's phone numbers
	ActionViewUserPhoneNumbers   = "view_user_phone_numbers"   // Action when a user's phone numbers are viewed
	ActionDeleteUserPhoneNumber  = "delete_user_phone_number"  // Action when a user's phone number is deleted
	ActionDeleteFile             = "delete_file"               // Action for deleting a file

	// -- Actor Roles --
	ActorRoleSuperAdmin = "super_admin" // A super administrator of the system
	ActorRoleAdmin      = "admin"       // A standard administrative user
	ActorRoleUser       = "user"        // A regular user acting on their own account

	// -- Entity Types --
	EntityTypeUser = "user" // Entity type representing a regular user
)
