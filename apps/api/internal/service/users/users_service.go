package usersservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"odiup/api/internal/db"
	"odiup/api/internal/db/queries"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"
)

type BodiesService interface {
	GetLocationNames(ctx context.Context, countryID, stateID int16, cityID int32) (string, string, string)
}

// UsersService provides operations for managing user data and caching.
type UsersService struct {
	queries       *queries.Queries
	rdb           *redis.Client
	bodiesService BodiesService
}

// CachedReferralCodeInfo represents the cached referrer details stored in Redis.
type CachedReferralCodeInfo struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// NewUsersService initializes and returns a new UsersService.
func NewUsersService(q *queries.Queries, rdb *redis.Client, bodiesService BodiesService) *UsersService {
	return &UsersService{
		queries:       q,
		rdb:           rdb,
		bodiesService: bodiesService,
	}
}

// GetUserByFakeID retrieves a user's details including their location names (Country, State, City).
func (s *UsersService) GetUserByFakeID(ctx context.Context, fakeID pgtype.Int8) (queries.UserWithPlaces, error) {
	if !fakeID.Valid {
		return queries.UserWithPlaces{}, errors.New("invalid fake id")
	}

	// Check Redis cache first
	userInfoKey := fmt.Sprintf("%s%d", db.RedisUserInfo, fakeID.Int64)
	userInfoJSON, err := s.rdb.Get(ctx, userInfoKey).Result()
	if err == nil {
		var userWithPlaces queries.UserWithPlaces
		if err := json.Unmarshal([]byte(userInfoJSON), &userWithPlaces); err == nil {
			return userWithPlaces, nil
		}
	}

	// Fetch user info from DB
	user, err := s.queries.GetUserByFakeID(ctx, fakeID)
	if err != nil {
		return queries.UserWithPlaces{}, fmt.Errorf("user not found: %w", err)
	}

	var roles queries.CachedUserRoles
	if user.HasRole.Valid && user.HasRole.Bool {
		if r, err := s.GetUserRoles(ctx, user.ID); err == nil {
			roles = r
		}
	}

	// attach the user countryName, stateName, cityName to the user info that will be cached in redis
	var countryName, stateName, cityName string
	if s.bodiesService != nil {
		countryName, stateName, cityName = s.bodiesService.GetLocationNames(ctx, user.CurrentCountry, user.CurrentState, user.CurrentCity.Int32)
	}

	// Create a copy of the user and obscure sensitive fields for caching
	userForCache := user
	userForCache.PasswordHash = "---"
	userForCache.Phone.String = "---"
	userForCache.Email = "---"

	// Cache it in Redis
	userWithPlacesForCache := queries.UserWithPlaces{
		GetUserByFakeIDRow: userForCache,
		CountryName:        countryName,
		StateName:          stateName,
		CityName:           cityName,
		Roles:              roles,
	}

	// cache the user data in redis
	userJSON, err := json.Marshal(userWithPlacesForCache)
	if err == nil {
		s.rdb.Set(ctx, userInfoKey, userJSON, db.RedisFiveYearsTTL) // 5 years expires
	}

	return userWithPlacesForCache, nil
}

// GetUsersByFakeIDs retrieves multiple users optimally.
// It uses Redis MGET to fetch cached users in a single round-trip,
// and uses an errgroup to concurrently fetch any cache misses from the database.
func (s *UsersService) GetUsersByFakeIDs(ctx context.Context, fakeIDs []int64) ([]queries.UserWithPlaces, error) {
	if len(fakeIDs) == 0 {
		return []queries.UserWithPlaces{}, nil
	}

	// put the keys of the users in a slice
	keys := make([]string, len(fakeIDs))
	for i, id := range fakeIDs {
		keys[i] = fmt.Sprintf("%s%d", db.RedisUserInfo, id)
	}

	// Fetch from Redis via MGET
	// MGet returns interface{} slice. If a key is missed, the value is nil.
	cachedUsers, err := s.rdb.MGet(ctx, keys...).Result()
	if err != nil && err != redis.Nil {
		return nil, fmt.Errorf("failed to mget users from redis: %w", err)
	}

	// init the results and missed indices slice
	results := make([]queries.UserWithPlaces, len(fakeIDs))
	var missedIndices []int // slice for missed results

	// loop through the cached values
	for i, cachedUser := range cachedUsers {
		if cachedUser != nil {
			userValue, ok := cachedUser.(string)
			if ok {
				var user queries.UserWithPlaces
				if err := json.Unmarshal([]byte(userValue), &user); err == nil {
					results[i] = user
					continue // skip the missedIndices below
				}
			}
		}

		// If we reach here, it's a cache miss or invalid JSON
		missedIndices = append(missedIndices, i)
	}

	if len(missedIndices) > 0 {
		var g errgroup.Group // errgroup will run the GetUserByFakeID in a separate goroutine for each missed index
		// Unleash full concurrency! RDS Proxy will handle the DB connections.
		var mu sync.Mutex // mutex to protect the results slice from race conditions

		for _, idx := range missedIndices {
			fakeID := fakeIDs[idx]
			g.Go(func() error {
				// s.GetUserByFakeID handles fetching from DB and caching it in Redis
				user, err := s.GetUserByFakeID(ctx, pgtype.Int8{Int64: fakeID, Valid: true})
				if err != nil {
					// Return error to short-circuit if a critical failure occurs
					return err
				}

				// The Mutex doesn't "know" it's protecting the 'results' slice.
				// Instead, it locks this exact path of code execution.
				// If Goroutine A is between Lock() and Unlock(), Goroutine B will be paused at Lock()
				// waiting for the door to open, guaranteeing that only one goroutine modifies the slice at a time.
				// what ever is in-between mu.Lock() and mu.Unlock() can only be accessed by one Goroutine at a time
				mu.Lock()
				results[idx] = user
				mu.Unlock() // allows other Goroutine to continue from mu.Lock()

				return nil
			})
		}

		if err := g.Wait(); err != nil {
			return nil, err
		}
	}

	return results, nil
}

// InvalidateCachedUserInfo invalidates the cached user information in Redis.
// This function should be called anytime a user's details changes
func (s *UsersService) InvalidateCachedUserInfo(ctx context.Context, fakeID int64) error {
	userInfoKey := fmt.Sprintf("%s%d", db.RedisUserInfo, fakeID)
	return s.rdb.Del(ctx, userInfoKey).Err()
}

// InvalidateCachedUserRoles invalidates the cached user roles in Redis.
// This function should be called anytime a user's roles change.
func (s *UsersService) InvalidateCachedUserRoles(ctx context.Context, userID int64) error {
	userRolesKey := fmt.Sprintf("%s%d", db.RedisUserRoles, userID)
	return s.rdb.Del(ctx, userRolesKey).Err()
}

// GetUserRoles fetches the roles assigned to a specific user, utilizing Redis caching.
func (s *UsersService) GetUserRoles(ctx context.Context, userID int64) (queries.CachedUserRoles, error) {
	userRolesKey := fmt.Sprintf("%s%d", db.RedisUserRoles, userID)

	// first redis to see if the roles have been cached
	rolesJSON, err := s.rdb.Get(ctx, userRolesKey).Result()
	if err == nil {
		var cachedRoles queries.CachedUserRoles
		if err := json.Unmarshal([]byte(rolesJSON), &cachedRoles); err == nil {
			return cachedRoles, nil
		}
	}

	// Fetch from DB if not in Redis
	roles, err := s.queries.GetUserRoles(ctx, userID)
	if err != nil {
		return queries.CachedUserRoles{}, err
	}

	var rolesCode []string
	for _, r := range roles {
		rolesCode = append(rolesCode, r.Code)
	}

	cachedRoles := queries.CachedUserRoles{
		Roles:     roles,
		RolesCode: rolesCode,
	}

	// Cache it in Redis
	rolesJSONBytes, err := json.Marshal(cachedRoles)
	if err == nil {
		s.rdb.Set(ctx, userRolesKey, rolesJSONBytes, db.RedisFiveYearsTTL) // expires in 5years
	}

	return cachedRoles, nil
}

// AssignUserRole assigns a specific role to a user and invalidates the user's role cache.
func (s *UsersService) AssignUserRole(ctx context.Context, userID int64, fakeID int64, code string, whoAssigned int64) error {
	role, err := s.queries.GetRoleByCode(ctx, code)
	if err != nil {
		return err
	}
	err = s.queries.AssignUserRole(ctx, queries.AssignUserRoleParams{
		UserID:            userID,
		RoleID:            role.ID,
		RoleCode:          role.Code,
		WhoAssignedUserID: whoAssigned,
	})
	if err != nil {
		return err
	}

	// Update the user_table, updates has_role to true
	_ = s.queries.UpdateUserHasRole(ctx, queries.UpdateUserHasRoleParams{
		ID:      userID,
		HasRole: pgtype.Bool{Bool: true, Valid: true},
	})

	_ = s.InvalidateCachedUserRoles(ctx, userID) // Invalidate the user-roles cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)  // Invalidate user info cache

	return nil
}

// RemoveUserRole removes a specific role from a user and updates has_role if needed.
func (s *UsersService) RemoveUserRole(ctx context.Context, userID int64, fakeID int64, code string) error {
	err := s.queries.RemoveUserRole(ctx, queries.RemoveUserRoleParams{
		UserID:   userID,
		RoleCode: code,
	})
	if err != nil {
		return err
	}

	// Check if user has any roles left
	hasRole, err := s.queries.CheckUserHasAnyRole(ctx, userID)
	if err != nil {
		return err
	}
	_ = s.queries.UpdateUserHasRole(ctx, queries.UpdateUserHasRoleParams{
		ID:      userID,
		HasRole: pgtype.Bool{Bool: hasRole, Valid: true},
	})

	_ = s.InvalidateCachedUserRoles(ctx, userID) // Invalidate the roles cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)  // Invalidate user info cache

	return nil
}

// UpdateUserProfile updates basic user profile details and invalidates the user info cache.
func (s *UsersService) UpdateUserProfile(ctx context.Context, id int64, fakeID int64, firstName, lastName, middleName, gender, avatar string, avatarFileId *int64, countryID, stateID int16, cityID int32) error {
	avatarFileIdPg := pgtype.Int8{Valid: false}
	if avatarFileId != nil {
		avatarFileIdPg = pgtype.Int8{Int64: *avatarFileId, Valid: true}
	}

	_, err := s.queries.UpdateUserProfile(ctx, queries.UpdateUserProfileParams{
		ID:             id,
		FirstName:      firstName,
		LastName:       lastName,
		MiddleName:     pgtype.Text{String: middleName, Valid: middleName != ""},
		Gender:         pgtype.Text{String: gender, Valid: gender != ""},
		Avatar:         pgtype.Text{String: avatar, Valid: avatar != ""},
		AvatarFileID:   avatarFileIdPg,
		CurrentCountry: countryID,
		CurrentState:   stateID,
		CurrentCity:    pgtype.Int4{Int32: cityID, Valid: cityID != 0},
	})
	if err != nil {
		return err
	}

	// Invalidate the cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)
	return nil
}

// ListUsers retrieves a paginated list of users based on provided parameters.
func (s *UsersService) ListUsers(ctx context.Context, arg queries.ListUsersParams) ([]queries.ListUsersRow, error) {
	return s.queries.ListUsers(ctx, arg)
}

// DeleteUserAccount removes a user by ID and invalidates their user info cache.
func (s *UsersService) DeleteUserAccount(ctx context.Context, id int64, fakeID int64) error {
	err := s.queries.DeleteUser(ctx, id)
	if err != nil {
		return err
	}

	// Invalidate the cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)
	return nil
}

// AdminUpdateUser allows admins to perform a comprehensive update of user details.
func (s *UsersService) AdminUpdateUser(ctx context.Context, id int64, fakeID int64, firstName, lastName, middleName, username, gender, avatar string, avatarFileId *int64, countryID, stateID int16, cityID int32, stateOfOrigin int16) error {
	avatarFileIdPg := pgtype.Int8{Valid: false}
	if avatarFileId != nil {
		avatarFileIdPg = pgtype.Int8{Int64: *avatarFileId, Valid: true}
	}

	_, err := s.queries.UpdateUserProfile(ctx, queries.UpdateUserProfileParams{
		ID:             id,
		FirstName:      firstName,
		LastName:       lastName,
		MiddleName:     pgtype.Text{String: middleName, Valid: middleName != ""},
		Gender:         pgtype.Text{String: gender, Valid: gender != ""},
		Avatar:         pgtype.Text{String: avatar, Valid: avatar != ""},
		AvatarFileID:   avatarFileIdPg,
		CurrentCountry: countryID,
		CurrentState:   stateID,
		CurrentCity:    pgtype.Int4{Int32: cityID, Valid: cityID != 0},
	})
	if err != nil {
		return err
	}

	// Invalidate the cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)
	return nil
}

// ResetUserAvatar clears the user's avatar and invalidates their cached user info.
func (s *UsersService) ResetUserAvatar(ctx context.Context, userID int64, fakeID int64) error {
	err := s.queries.UpdateUserAvatar(ctx, queries.UpdateUserAvatarParams{
		ID:           userID,
		Avatar:       pgtype.Text{Valid: false},
		AvatarFileID: pgtype.Int8{Valid: false},
	})
	if err != nil {
		return err
	}

	// invalidate the cache
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)
	return nil
}

// GetUserPhoneNumbersByUserID retrieves a user's phone numbers, prioritizing Redis cache.
func (s *UsersService) GetUserPhoneNumbersByUserID(ctx context.Context, userID int64) ([]queries.UsersPhoneNumber, error) {
	// Check Redis
	userPhoneNumbersKey := fmt.Sprintf("%s%d", db.RedisUserPhoneNumbers, userID)
	phoneNumbersJSON, err := s.rdb.Get(ctx, userPhoneNumbersKey).Result()
	if err == nil {
		var phoneNumbers []queries.UsersPhoneNumber
		if err := json.Unmarshal([]byte(phoneNumbersJSON), &phoneNumbers); err == nil {
			return phoneNumbers, nil
		}
	}

	// Fetch from DB if not in Redis
	phoneNumbers, err := s.queries.GetUserPhoneNumbersByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Cache it in Redis
	phoneNumbersJSONBytes, err := json.Marshal(phoneNumbers)
	if err == nil {
		s.rdb.Set(ctx, userPhoneNumbersKey, phoneNumbersJSONBytes, db.RedisFiveYearsTTL) // 5years TTL
	}

	return phoneNumbers, nil
}

// PhonePayload represents the incoming data structure for updating phone numbers.
type PhonePayload struct {
	ID         int64  `json:"id"`
	Phone      string `json:"phone"`
	Phonecode  string `json:"phonecode"`
	RawInput   string `json:"raw_input"`
	OnWhatsapp string `json:"on_whatsapp"`
	IsDefault  bool   `json:"is_default"`
}

// UpdateUserPhoneNumbers creates or updates multiple phone numbers for a user.
func (s *UsersService) UpdateUserPhoneNumbers(ctx context.Context, userID int64, fakeID int64, phones []PhonePayload) error {
	// Count how many new phone numbers (where ID is 0) the user is attempting to add
	// and ensure no more than 1 phone number is set as default
	newPhonesCount := 0
	defaultPhonesCount := 0

	for _, p := range phones {
		if p.IsDefault {
			defaultPhonesCount++
		}
		if p.ID == 0 {
			// checks if the phone-number already exist
			if s.CheckPhone(ctx, p.Phone) {
				return fmt.Errorf("phone number already exists")
			}
			newPhonesCount++
		}
	}

	if defaultPhonesCount <= 0 {
		return fmt.Errorf("at least one phone number must be set as default")
	}
	if defaultPhonesCount > 1 {
		return fmt.Errorf("only one phone number can be set as default")
	}

	// If there are new phone numbers, ensure that adding them doesn't exceed the max limit of 5
	if newPhonesCount > 0 {
		// Fetch the total count of both active and inactive phone numbers for this user
		currentCount, err := s.queries.CountAllUserPhoneNumbers(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to check current phone numbers: %w", err)
		}

		// Reject the request if the total would exceed the 5 phone number limit
		if int(currentCount)+newPhonesCount > 5 {
			return fmt.Errorf("maximum of 5 phone numbers reached, if you'd like to add more, please contact the customer support")
		}
	}

	// Update or create phone numbers
	for _, p := range phones {
		whatsappVal := false
		if p.OnWhatsapp == "yes" {
			whatsappVal = true
		}
		onWhatsapp := pgtype.Bool{Bool: whatsappVal, Valid: true}
		isDefault := pgtype.Bool{Bool: p.IsDefault, Valid: true}

		// if p.ID == 0, it means the phone number is new, so create it
		if p.ID == 0 {
			if p.Phone == "" {
				return fmt.Errorf("phone number cannot be empty")
			}

			// create the phone-number in the postgres db
			_, err := s.queries.CreatePhoneNumber(ctx, queries.CreatePhoneNumberParams{
				UserID:     userID,
				Phone:      p.Phone, // Should be fully formatted E.164
				Phonecode:  p.Phonecode,
				RawInput:   p.RawInput,
				OnWhatsapp: onWhatsapp,
				IsDefault:  isDefault,
			})
			if err != nil {
				return err
			}

			// Cache the new phone number to fakeID mapping
			err = s.rdb.Set(ctx, db.RedisPhoneFakeID+p.Phone, fakeID, 0).Err()
			if err != nil {
				return err
			}
		} else {
			// update the user's phone-number in the postgres db
			err := s.queries.UpdatePhoneNumber(ctx, queries.UpdatePhoneNumberParams{
				ID:         p.ID,
				UserID:     userID,
				OnWhatsapp: onWhatsapp,
				IsDefault:  isDefault,
			})
			if err != nil {
				return err
			}
		}
	}

	// Invalidate the active cached user phone-numbers
	userPhoneNumbersKey := fmt.Sprintf("%s%d", db.RedisUserPhoneNumbers, userID)
	s.rdb.Del(ctx, userPhoneNumbersKey)

	return nil
}

// DeleteUserPhoneNumber removes a specific phone number record by its ID.
func (s *UsersService) DeleteUserPhoneNumber(ctx context.Context, id int64, userID int64) error {
	err := s.queries.DeleteUserPhoneNumber(ctx, queries.DeleteUserPhoneNumberParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		return err
	}

	// Invalidate the active cached user phone-numbers
	userPhoneNumbersKey := fmt.Sprintf("%s%d", db.RedisUserPhoneNumbers, userID)
	s.rdb.Del(ctx, userPhoneNumbersKey)

	return nil
}

// MakeUserSuperAdmin promotes a specific user to the superadmin role.
func (s *UsersService) MakeUserSuperAdmin(ctx context.Context, username string) error {
	allowed := map[string]bool{
		"stanley": true, "stanley_chukwu": true, "stanleychukwu": true,
		"daniel": true, "daniel_chukwu": true, "danielchukwu": true,
	}

	if !allowed[username] {
		return fmt.Errorf("username not authorized for superadmin promotion")
	}

	redisKey := fmt.Sprintf("%s%s", db.RedisUsernameFakeID, username)
	val, err := s.rdb.Get(ctx, redisKey).Result()
	if err != nil {
		if err == redis.Nil {
			return fmt.Errorf("user not found in registry")
		}
		return fmt.Errorf("redis error: %w", err)
	}

	fakeID, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid fake id in redis: %w", err)
	}

	user, err := s.GetUserByFakeID(ctx, pgtype.Int8{Int64: fakeID, Valid: true})
	if err != nil {
		return fmt.Errorf("failed to fetch user details: %w", err)
	}

	// 1. Get user roles
	rolesData, err := s.GetUserRoles(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("failed to fetch user roles: %w", err)
	}

	// 2. Check if the user already has the super_admin role
	for _, r := range rolesData.RolesCode {
		if r == "super_admin" {
			// Already has the role, no need to assign again
			return nil
		}
	}

	// 3. Assign the role in DB
	err = s.AssignUserRole(ctx, user.ID, fakeID, "super_admin", 0)
	if err != nil {
		return fmt.Errorf("failed to assign super_admin role: %w", err)
	}

	return nil
}

// UpdateUserRoles replaces a user's roles.
func (s *UsersService) UpdateUserRoles(ctx context.Context, userID int64, fakeID int64, roles []string, whoAssigned int64) error {
	// Get existing roles
	currentRolesData, err := s.GetUserRoles(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to fetch current roles: %w", err)
	}

	// Create a map of current roles for quick lookup
	currentRolesMap := make(map[string]bool)
	for _, rCode := range currentRolesData.RolesCode {
		currentRolesMap[rCode] = true
	}

	// Create a map of new roles for quick lookup
	newRolesMap := make(map[string]bool)
	for _, roleCode := range roles {
		newRolesMap[roleCode] = true
	}

	// Identify and assign roles to ADD
	for roleCode := range newRolesMap {
		if !currentRolesMap[roleCode] {
			err = s.AssignUserRole(ctx, userID, fakeID, roleCode, whoAssigned)
			if err != nil {
				return fmt.Errorf("failed to add role %s: %w", roleCode, err)
			}
		}
	}

	// 3. Identify and remove roles to DELETE
	for roleCode := range currentRolesMap {
		if !newRolesMap[roleCode] {
			err = s.RemoveUserRole(ctx, userID, fakeID, roleCode)
			if err != nil {
				return fmt.Errorf("failed to remove role %s: %w", roleCode, err)
			}
		}
	}

	// invalidate the user cache here
	_ = s.InvalidateCachedUserInfo(ctx, fakeID)

	return nil
}

// function: check if the username already exist in redis and in the postgres db
func (s *UsersService) CheckUsername(ctx context.Context, username string) bool {
	cacheKey := db.RedisUsernameFakeID + username

	// checks the cache first
	exists, _ := s.rdb.Exists(ctx, cacheKey).Result()
	if exists > 0 {
		return true
	}

	// checks the users table
	fakeID, err := s.queries.GetFakeIDByUsername(ctx, pgtype.Text{String: username, Valid: true})
	if err == nil && fakeID.Valid {
		s.rdb.Set(ctx, cacheKey, fakeID.Int64, db.RedisFiveYearsTTL)
		return true
	}

	return false
}

// InvalidateUsernameCache deletes a specific username from Redis
func (s *UsersService) InvalidateUsernameCache(ctx context.Context, username string) {
	cacheKey := db.RedisUsernameFakeID + username
	s.rdb.Del(ctx, cacheKey)
}

// function: checks if the email already exists in redis and in the postgres db
func (s *UsersService) CheckEmail(ctx context.Context, email string) bool {
	cacheKey := db.RedisEmailFakeID + email

	// checks the cache first
	exists, _ := s.rdb.Exists(ctx, cacheKey).Result()
	if exists > 0 {
		return true
	}

	// checks the users table
	fakeID, err := s.queries.GetFakeIDByEmail(ctx, email)
	if err == nil && fakeID.Valid {
		s.rdb.Set(ctx, cacheKey, fakeID.Int64, db.RedisFiveYearsTTL)
		return true
	}

	return false
}

// function: checks if the phone exists in redis and in the postgres db
func (s *UsersService) CheckPhone(ctx context.Context, phone string) bool {
	cacheKey := db.RedisPhoneFakeID + phone

	// checks the cache first
	exists, _ := s.rdb.Exists(ctx, cacheKey).Result()
	if exists > 0 {
		return true
	}

	// checks the users table
	fakeID, err := s.queries.GetFakeIDByPhone(ctx, pgtype.Text{String: phone, Valid: true})
	if err == nil && fakeID.Valid {
		s.rdb.Set(ctx, cacheKey, fakeID.Int64, db.RedisFiveYearsTTL)
		return true
	}

	// fallback: check the users_phone_numbers table
	fakeID, err = s.queries.GetFakeIDByAdditionalPhone(ctx, phone)
	if err == nil && fakeID.Valid {
		s.rdb.Set(ctx, cacheKey, fakeID.Int64, db.RedisFiveYearsTTL)
		return true
	}

	return false
}
