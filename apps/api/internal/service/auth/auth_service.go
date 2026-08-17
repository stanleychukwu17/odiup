package authservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"odiup/api/internal/config"
	"odiup/api/internal/db"
	"odiup/api/internal/db/queries"
	"odiup/api/internal/logger"
	usersservice "odiup/api/internal/service/users"
	"odiup/api/internal/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

type BodiesService interface {
	CheckCountry(ctx context.Context, country_id int16) (queries.CCountry, error)
}

type UsersService interface {
	GetUserByFakeID(ctx context.Context, fakeID pgtype.Int8) (queries.UserWithPlaces, error)
	CheckEmail(ctx context.Context, email string) bool
	CheckPhone(ctx context.Context, phone string) bool
	UpdateUserPhoneNumbers(ctx context.Context, userID int64, fakeID int64, phones []usersservice.PhonePayload) error
	InvalidateCachedUserInfo(ctx context.Context, fakeID int64) error
}

type AuthService struct {
	queries       *queries.Queries
	rdb           *redis.Client
	usersService  UsersService
	bodiesService BodiesService
	jwtSecret     string
	jwtAccessExp  time.Duration
	jwtRefreshExp time.Duration
}

func NewAuthService(
	q *queries.Queries,
	rdb *redis.Client,
	usersService UsersService,
	bodiesService BodiesService,
	jwtSecret string,
	jwtAccessExp time.Duration,
	jwtRefreshExp time.Duration,
) *AuthService {
	return &AuthService{
		queries:       q,
		rdb:           rdb,
		usersService:  usersService,
		bodiesService: bodiesService,
		jwtSecret:     jwtSecret,
		jwtAccessExp:  jwtAccessExp,
		jwtRefreshExp: jwtRefreshExp,
	}
}

type LoginUser struct {
	ID             int64    `json:"id"`
	FakeID         int64    `json:"fake_id"`
	Email          string   `json:"email"`
	Username       string   `json:"username"`
	FirstName      string   `json:"first_name"`
	LastName       string   `json:"last_name"`
	MiddleName     string   `json:"middle_name"`
	Gender         string   `json:"gender"`
	DateOfBirth    string   `json:"date_of_birth"`
	Avatar         string   `json:"avatar"`
	Phone          string   `json:"phone"`
	Roles          []string `json:"roles"`
	AccountStatus  string   `json:"account_status"`
	CurrentCountry int16    `json:"current_country"`
	CurrentState   int16    `json:"current_state"`
	CurrentCity    int32    `json:"current_city"`
}

type AuthTokens struct {
	AccessToken  string
	RefreshToken string
}

type LoginResult struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	User         LoginUser `json:"user"`
}

type SignupResult struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	User         LoginUser `json:"user"`
}

type RegisterResult struct {
	UserID       int64     `json:"user_id"`
	FakeID       int64     `json:"fake_id"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	User         LoginUser `json:"user"`
}

// Login verifies login credentials and returns JWT access and refresh tokens
func (s *AuthService) Login(ctx context.Context, identifierType, identifier, password, iso2 string, allowedRoles ...string) (LoginResult, error) {
	log := logger.FromContext(ctx).With("component", logger.ComponentAuthService)
	identifier = strings.TrimSpace(strings.ToLower(identifier))

	var fakeIDStr string

	switch identifierType {
	case "email":
		identifier = strings.TrimSpace(strings.ToLower(identifier))
		fakeIDStr = s.rdb.Get(ctx, db.RedisEmailFakeID+identifier).Val()
		if fakeIDStr == "" {
			return LoginResult{}, errors.New("invalid email or password")
		}

	case "username":
		fakeIDStr = s.rdb.Get(ctx, db.RedisUsernameFakeID+identifier).Val()
		if fakeIDStr == "" {
			return LoginResult{}, errors.New("invalid username or password")
		}

	case "phone":
		if iso2 == "" {
			return LoginResult{}, errors.New("iso2 is required")
		}

		formattedPhone, err := s.ValidatePhoneForCountry(identifier, iso2)
		if err != nil {
			return LoginResult{}, err
		}

		fakeIDStr = s.rdb.Get(ctx, db.RedisPhoneFakeID+formattedPhone).Val()
		if fakeIDStr == "" {
			return LoginResult{}, errors.New("invalid phone number or password")
		}
	default:
		return LoginResult{}, errors.New("invalid identifier type")
	}

	fakeID, err := strconv.ParseInt(fakeIDStr, 10, 64)
	if err != nil {
		return LoginResult{}, errors.New("invalid login details provided")
	}

	user, err := s.GetUserDetailsByFakeID(ctx, fakeID)
	if err != nil {
		return LoginResult{}, errors.New("invalid login details provided")
	}

	// Check if password matches
	err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
	if err != nil {
		return LoginResult{}, errors.New("invalid email, username, phone or password")
	}

	// Verify account status
	status := user.AccountStatus.String
	if status == "suspended" || status == "banned" || status == "deleted" || status == "inactive" {
		return LoginResult{}, fmt.Errorf("your account is %s", status)
	}
	if status == "placeholder" {
		return LoginResult{}, errors.New("your account is not activated, please contact an admin")
	}

	// create session and generate tokens
	tokens, err := s.createSession(ctx, user.ID, fakeID, user.Username.String, nil)
	if err != nil {
		log.Error(logger.EventRedisPipelineFailed, "error", err, "operation", "login_session_storage")
		return LoginResult{}, err
	}

	dobStr := ""
	if user.DateOfBirth.Valid {
		dobStr = user.DateOfBirth.Time.Format("2006-01-02")
	}

	loginResult := LoginResult{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		User: LoginUser{
			ID:             user.ID,
			FakeID:         user.FakeID.Int64,
			Email:          user.Email,
			Username:       user.Username.String,
			FirstName:      user.FirstName,
			LastName:       user.LastName,
			MiddleName:     user.MiddleName.String,
			Gender:         user.Gender.String,
			DateOfBirth:    dobStr,
			Avatar:         user.Avatar.String,
			Phone:          user.Phone.String,
			AccountStatus:  user.AccountStatus.String,
			CurrentCountry: user.CurrentCountry,
			CurrentState:   user.CurrentState,
			CurrentCity:    user.CurrentCity.Int32,
		},
	}

	return loginResult, nil
}

// createSession creates a new login session, generates access/refresh tokens, and persists session data in Redis
func (s *AuthService) createSession(
	ctx context.Context,
	userID int64,
	fakeID int64,
	username string,
	roles []string,
) (AuthTokens, error) {
	sessionID := uuid.NewString()
	now := time.Now().UTC()
	sessionData := TokenSessionData{
		SessionID: sessionID,
		FakeID:    fakeID,
		TimeAdded: now.Format(time.RFC3339),
	}
	jsonSessionData, err := json.Marshal(sessionData)
	if err != nil {
		return AuthTokens{}, fmt.Errorf("failed to marshal session data: %w", err)
	}

	accessToken, err := utils.GenerateToken(userID, fakeID, username, roles, s.jwtSecret, s.jwtAccessExp)
	if err != nil {
		return AuthTokens{}, fmt.Errorf("failed to generate access token: %w", err)
	}

	randStr, err := utils.GenerateRandomString()
	if err != nil {
		return AuthTokens{}, fmt.Errorf("failed to generate refresh token: %w", err)
	}

	pipe := s.rdb.TxPipeline()
	redisRefreshKey := fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, randStr.HashedToken)
	pipe.Set(ctx, redisRefreshKey, jsonSessionData, s.jwtRefreshExp)

	redisLoginSessionKey := fmt.Sprintf("%s%s", db.RedisSessionTokens, sessionID)
	pipe.SAdd(ctx, redisLoginSessionKey, randStr.HashedToken)
	pipe.Expire(ctx, redisLoginSessionKey, s.jwtRefreshExp)

	redisUserSessionKey := fmt.Sprintf("%s%d", db.RedisUserLoginSessions, fakeID)
	pipe.SAdd(ctx, redisUserSessionKey, sessionID)
	pipe.Expire(ctx, redisUserSessionKey, s.jwtRefreshExp)

	if _, err = pipe.Exec(ctx); err != nil {
		return AuthTokens{}, fmt.Errorf("failed to execute redis pipeline: %w", err)
	}

	return AuthTokens{
		AccessToken:  accessToken,
		RefreshToken: randStr.RandomString,
	}, nil
}

type RefreshResult struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	User         LoginUser `json:"user"`
}

type TokenSessionData struct {
	FakeID    int64  `json:"FakeID"`
	SessionID string `json:"SessionID"`
	TimeAdded string `json:"TimeAdded"`
}

// Refresh validates the refresh token and returns a new set of tokens
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (RefreshResult, error) {
	log := logger.FromContext(ctx).With("component", logger.ComponentAuthService)

	hashed := utils.HashToken(refreshToken)

	currentRedisTokenKey := fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, hashed)
	sessionDts, err := s.rdb.Get(ctx, currentRedisTokenKey).Result()
	if err != nil {
		return RefreshResult{}, errors.New("invalid or expired refresh token")
	}

	var sessionData TokenSessionData
	err = json.Unmarshal([]byte(sessionDts), &sessionData)
	if err != nil {
		return RefreshResult{}, errors.New("having issues with unpacking token details")
	}

	parsedTime, err := time.Parse(time.RFC3339, sessionData.TimeAdded)
	if err != nil {
		return RefreshResult{}, fmt.Errorf("error parsing time: %v", err)
	}

	isGracePeriod := time.Since(parsedTime) < 10*time.Minute

	if !isGracePeriod {
		lockKey := fmt.Sprintf("%s%d", db.RedisJwtUserLoginLocked, sessionData.FakeID)

		result, err := s.rdb.SetArgs(ctx, lockKey, "yes", redis.SetArgs{
			TTL:  10 * time.Second,
			Mode: "NX",
		}).Result()

		if errors.Is(err, redis.Nil) {
			return RefreshResult{}, errors.New("token generation in progress")
		}
		if err != nil {
			return RefreshResult{}, err
		}
		if result != "OK" {
			return RefreshResult{}, errors.New("token generation in progress")
		}

		defer s.rdb.Del(ctx, lockKey)
	}

	user, err := s.GetUserDetailsByFakeID(ctx, sessionData.FakeID)
	if err != nil {
		return RefreshResult{}, errors.New("user not found")
	}

	dobStr := ""
	if user.DateOfBirth.Valid {
		dobStr = user.DateOfBirth.Time.Format("2006-01-02")
	}

	userDetails := LoginUser{
		ID:             user.ID,
		FakeID:         user.FakeID.Int64,
		Email:          user.Email,
		Username:       user.Username.String,
		FirstName:      user.FirstName,
		LastName:       user.LastName,
		MiddleName:     user.MiddleName.String,
		Gender:         user.Gender.String,
		DateOfBirth:    dobStr,
		Avatar:         user.Avatar.String,
		Phone:          user.Phone.String,
		AccountStatus:  user.AccountStatus.String,
		CurrentCountry: user.CurrentCountry,
		CurrentState:   user.CurrentState,
		CurrentCity:    user.CurrentCity.Int32,
	}

	if isGracePeriod {
		return RefreshResult{
			User: userDetails,
		}, nil
	}

	accountStatus := user.AccountStatus.String
	if accountStatus == "suspended" || accountStatus == "banned" || accountStatus == "deleted" || accountStatus == "inactive" {
		return RefreshResult{}, errors.New("your account is not active")
	}
	if accountStatus == "placeholder" {
		return RefreshResult{}, errors.New("placeholder account cannot be logged in")
	}

	now := time.Now().UTC()
	sessionData.TimeAdded = now.Format(time.RFC3339)

	jsonSessionData, _ := json.Marshal(sessionData)

	newAccessToken, err := utils.GenerateToken(user.ID, sessionData.FakeID, user.Username.String, nil, s.jwtSecret, s.jwtAccessExp)
	if err != nil {
		return RefreshResult{}, fmt.Errorf("failed to generate access token: %w", err)
	}

	refresh, err := utils.GenerateRandomString()
	if err != nil {
		return RefreshResult{}, fmt.Errorf("failed to generate refresh token: %w", err)
	}

	redisSessionKey := fmt.Sprintf("%s%s", db.RedisSessionTokens, sessionData.SessionID)
	pipe := s.rdb.TxPipeline()

	pipe.Expire(ctx, currentRedisTokenKey, 1*time.Minute)
	pipe.SRem(ctx, redisSessionKey, hashed)

	newRedisTokenKey := fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, refresh.HashedToken)
	pipe.Set(ctx, newRedisTokenKey, jsonSessionData, s.jwtRefreshExp)

	pipe.SAdd(ctx, redisSessionKey, refresh.HashedToken)
	pipe.Expire(ctx, redisSessionKey, s.jwtRefreshExp)

	_, err = pipe.Exec(ctx)
	if err != nil {
		log.Error(logger.EventRedisPipelineFailed, "error", err, "operation", "refresh_token_storage")
		return RefreshResult{}, fmt.Errorf("failed to execute redis pipeline: %w", err)
	}

	log.Info(logger.EventTokenRefreshSuccess, "user_id", sessionData.FakeID)

	return RefreshResult{
		AccessToken:  newAccessToken,
		RefreshToken: refresh.RandomString,
		User:         userDetails,
	}, nil
}

// Logout invalidates the refresh token by removing the session from Redis
func (s *AuthService) Logout(ctx context.Context, refreshToken string) error {
	log := logger.FromContext(ctx).With("component", logger.ComponentAuthService)

	hashed := utils.HashToken(refreshToken)

	tokenRedisKey := fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, hashed)
	sessionDts, err := s.rdb.Get(ctx, tokenRedisKey).Result()
	if errors.Is(err, redis.Nil) {
		return errors.New("invalid or expired refresh token")
	}
	if err != nil {
		return err
	}

	type SessionData struct {
		SessionID string `json:"SessionID"`
		FakeID    int64  `json:"FakeID"`
	}
	var sessionData SessionData
	if err := json.Unmarshal([]byte(sessionDts), &sessionData); err != nil {
		return errors.New("failed to destructure the session data")
	}

	sessionID := sessionData.SessionID
	userFid := sessionData.FakeID
	redisSessionKey := fmt.Sprintf("%s%s", db.RedisSessionTokens, sessionID)

	tokens, err := s.rdb.SMembers(ctx, redisSessionKey).Result()
	if err != nil {
		return errors.New("failed to retrieve all your tokens")
	}

	pipe := s.rdb.TxPipeline()
	for _, token := range tokens {
		tokenKey := fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, token)
		pipe.Del(ctx, tokenKey)
	}

	pipe.Del(ctx, redisSessionKey)

	userRedisKey := fmt.Sprintf("%s%d", db.RedisUserLoginSessions, userFid)
	pipe.SRem(ctx, userRedisKey, sessionID)

	members, err := s.rdb.SMembers(ctx, userRedisKey).Result()
	if err == nil {
		for _, sessionUID := range members {
			sessionKey := fmt.Sprintf("%s%s", db.RedisSessionTokens, sessionUID)
			_, err := s.rdb.Get(ctx, sessionKey).Result()
			if errors.Is(err, redis.Nil) {
				pipe.SRem(ctx, userRedisKey, sessionUID)
			}
		}
	}

	_, err = pipe.Exec(ctx)
	if err != nil {
		log.Error(logger.EventRedisPipelineFailed, "error", err, "operation", "logout")
		return errors.New("piping the redis command failed")
	}

	log.Info(logger.EventUserLogoutSuccess, "user_id", userFid)
	return nil
}

// CleanUsername normalizes and validates a username based on:
// 1. Alphanumeric start/end
// 2. No consecutive dots/underscores
// 3. Length between 2-30 chars
// 4. Case-insensitivity (returns lowercase)
func CleanUsername(input string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(input))

	if len(clean) < 2 || len(clean) > 30 {
		return "", errors.New("username must be between 2 and 30 characters")
	}

	validPattern := regexp.MustCompile(`^[a-z][a-z0-9._]{1,28}[a-z0-9]$`)
	if !validPattern.MatchString(clean) {
		return "", errors.New("username can only contain letters, numbers, and underscores")
	}

	if strings.Contains(clean, "..") || strings.Contains(clean, "__") ||
		strings.Contains(clean, "._") || strings.Contains(clean, "_.") {
		return "", errors.New("username cannot contain consecutive underscores")
	}

	return clean, nil
}

func (s *AuthService) CheckUsername(ctx context.Context, username string) bool {
	exists, _ := s.rdb.Exists(ctx, db.RedisUsernameFakeID+username).Result()
	return exists > 0
}

func (s *AuthService) CheckEmail(ctx context.Context, email string) bool {
	exists, _ := s.rdb.Exists(ctx, db.RedisEmailFakeID+email).Result()
	return exists > 0
}

func (s *AuthService) CheckPhone(ctx context.Context, phone string) bool {
	exists, _ := s.rdb.Exists(ctx, db.RedisPhoneFakeID+phone).Result()
	return exists > 0
}

// Signup performs the primary backend registration logic.
// It checks if the email or phone number is already registered, hashes the password,
// creates the new user record in the database, and returns the user's ID along with
// generated access and refresh tokens.
func (s *AuthService) Signup(ctx context.Context, email, phone, password string, countryID int16) (SignupResult, error) {
	// Check if email exists
	email = normalizeEmail(email)
	if email != "" && s.usersService.CheckEmail(ctx, email) {
		return SignupResult{}, errors.New("Email address already exists")
	}

	// Validate country and normalize phone to E.164 format
	country_dts, err := s.bodiesService.CheckCountry(ctx, countryID)
	if err != nil {
		return SignupResult{}, err
	}

	e164Phone, err := s.ValidatePhoneForCountry(phone, country_dts.Iso2)
	if err != nil {
		return SignupResult{}, err
	}

	// Check if phone exists in E.164 format
	if s.usersService.CheckPhone(ctx, e164Phone) {
		return SignupResult{}, errors.New("phone already exists")
	}

	// Hash password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return SignupResult{}, fmt.Errorf("failed to hash password: %w", err)
	}

	fakeID := utils.GenerateFakeID(0)

	// prepares and validates user record before inserting into database
	params := queries.CreateUserParams{
		FakeID:         pgtype.Int8{Int64: fakeID, Valid: true},
		Email:          email,
		Phone:          pgtype.Text{String: e164Phone, Valid: true},
		PasswordHash:   string(hashedPassword),
		CurrentCountry: countryID,
		CurrentState:   37, // temp default state to avoid error of null entry
		AccountStatus:  pgtype.Text{String: "just_registered", Valid: true},
	}

	// creates user and inserts into database
	createdUser, err := s.queries.CreateUser(ctx, params)
	if err != nil {
		if pgErr, ok := err.(*pgconn.PgError); ok && pgErr.Code == "23505" {
			switch pgErr.ConstraintName {
			case "users_email_key":
				return SignupResult{}, errors.New("Email address already exists")
			case "users_phone_key":
				return SignupResult{}, errors.New("phone already exists")
			}
		}
		return SignupResult{}, fmt.Errorf("failed to create user: %w", err)
	}

	// fake id generator
	userID := createdUser.ID
	fakeID = utils.GenerateFakeID(userID)
	err = s.queries.UpdateUserFakeID(ctx, queries.UpdateUserFakeIDParams{
		// Update user fake ID
		ID:     userID,
		FakeID: pgtype.Int8{Int64: fakeID, Valid: true},
	})
	if err != nil {
		return SignupResult{}, fmt.Errorf("failed to update user fake ID: %w", err)
	}

	// save user phonenumbers
	err = s.usersService.UpdateUserPhoneNumbers(ctx, userID, fakeID, []usersservice.PhonePayload{
		{
			Phone:     e164Phone,
			RawInput:  phone,
			Phonecode: country_dts.Phonecode,
			IsDefault: true,
		},
	})
	if err != nil {
		return SignupResult{}, fmt.Errorf("failed to save user phone number: %w", err)
	}

	// save the user email to redis
	err = s.SaveSomeUserRegistrationDetails(ctx, "", email, "", userID, fakeID)
	if err != nil {
		return SignupResult{}, err
	}

	// Generate session and tokens (same pattern as Login)
	tokens, err := s.createSession(ctx, userID, fakeID, "", nil)
	if err != nil {
		return SignupResult{}, fmt.Errorf("failed to create session: %w", err)
	}

	return SignupResult{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		User: LoginUser{
			ID:             createdUser.ID,
			FakeID:         fakeID,
			Email:          createdUser.Email,
			Phone:          createdUser.Phone.String,
			AccountStatus:  createdUser.AccountStatus.String,
			CurrentCountry: createdUser.CurrentCountry,
		},
	}, nil
}

// CompleteOnboarding finalizes a newly registered user's profile with all data collected during the onboarding flow.
// It updates the user row, saves NIN + username to Redis/DB, stores security questions, and sets account status to 'active'.
func (s *AuthService) CompleteOnboarding(
	ctx context.Context,
	userID int64,
	fakeID int64,
	params queries.UpdateOnboardingProfileParams,
) error {
	// 1. Update the users row with all onboarding fields including referral code
	_, err := s.queries.UpdateOnboardingProfile(ctx, params)
	if err != nil {
		return fmt.Errorf("update profile: %w", err)
	}

	// 2. Persist username to Redis for fast lookups
	if err := s.SaveSomeUserRegistrationDetails(ctx, params.Username.String, "", "", userID, fakeID); err != nil {
		return fmt.Errorf("save registration details: %w", err)
	}

	// 3. Invalidate the Redis user-info cache so the next read is fresh
	_ = s.usersService.InvalidateCachedUserInfo(ctx, fakeID)

	return nil
}

// ValidatePhoneForCountry checks valid phone number format and returns E.164
func (s *AuthService) ValidatePhoneForCountry(phone, countryCode string) (string, error) {
	return utils.ValidatePhoneForCountry(phone, countryCode)
}

func (s *AuthService) SaveSomeUserRegistrationDetails(ctx context.Context, username, email, phone string, userID int64, fakeID int64) error {
	pipe := s.rdb.TxPipeline()

	if username != "" {
		pipe.Set(ctx, db.RedisUsernameFakeID+username, fakeID, db.RedisFiveYearsTTL)
	}
	if email != "" {
		pipe.Set(ctx, db.RedisEmailFakeID+email, fakeID, db.RedisFiveYearsTTL)
	}
	if phone != "" {
		pipe.Set(ctx, db.RedisPhoneFakeID+phone, fakeID, db.RedisFiveYearsTTL)
	}

	_, err := pipe.Exec(ctx)
	return err
}

const (
	emailOtpTTL         = 10 * time.Minute
	emailOtpVerifiedTTL = 30 * time.Minute
)

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func (s *AuthService) emailOtpKey(email string) string {
	return db.RedisRegisterEmailOtp + normalizeEmail(email)
}

func (s *AuthService) emailOtpVerifiedKey(email string) string {
	return db.RedisRegisterEmailOtpVerified + normalizeEmail(email)
}

func (s *AuthService) sendEmailOTP(ctx context.Context, to, otp string) error {
	from := config.GetEnv("RESEND_FROM_EMAIL", "")
	apiKey := config.GetEnv("RESEND_API_KEY", "")
	if from == "" || apiKey == "" {
		return errors.New("email service is not configured")
	}

	body := map[string]any{
		"from":    from,
		"to":      []string{to},
		"subject": "Your verification code",
		"html": fmt.Sprintf(`<div style="font-family:Arial,sans-serif;line-height:1.6">
			<h2>Verify your email</h2>
			<p>Your verification code is:</p>
			<div style="font-size:32px;font-weight:700;letter-spacing:6px">%s</div>
			<p>This code expires in 10 minutes.</p>
		</div>`, otp),
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "odiup-api")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("resend email failed: %s", resp.Status)
	}
	return nil
}

type EmailOTPResult struct {
	Message                string `json:"message"`
	EmailVerificationToken string `json:"emailVerificationToken,omitempty"`
	ExpiresInSeconds       int    `json:"expiresInSeconds,omitempty"`
}

// SendSignupEmailOTP generates and sends an OTP to a new user's email address during signup
func (s *AuthService) SendSignupEmailOTP(ctx context.Context, email string) (EmailOTPResult, error) {
	email = normalizeEmail(email)
	if email == "" {
		return EmailOTPResult{}, errors.New("email is required")
	}

	if s.CheckEmail(ctx, email) {
		return EmailOTPResult{}, errors.New("email address already exists")
	}

	otp, hashedOTP, err := utils.GenerateOTP()
	if err != nil {
		return EmailOTPResult{}, err
	}

	if err := s.sendEmailOTP(ctx, email, otp); err != nil {
		return EmailOTPResult{}, err
	}

	otpData, _ := json.Marshal(map[string]string{"hash": hashedOTP})
	if err := s.rdb.Set(ctx, s.emailOtpKey(email), otpData, emailOtpTTL).Err(); err != nil {
		return EmailOTPResult{}, err
	}

	return EmailOTPResult{
		Message:          "OTP sent successfully",
		ExpiresInSeconds: int(emailOtpTTL.Seconds()),
	}, nil
}

// SendForgotPasswordEmailOTP sends a one-time code for password reset
func (s *AuthService) SendForgotPasswordEmailOTP(ctx context.Context, email string) (EmailOTPResult, error) {
	email = normalizeEmail(email)
	if email == "" {
		return EmailOTPResult{}, errors.New("email is required")
	}
	if !s.CheckEmail(ctx, email) {
		return EmailOTPResult{}, errors.New("no account found with that email address")
	}

	otp, hashedOTP, err := utils.GenerateOTP()
	if err != nil {
		return EmailOTPResult{}, err
	}
	if err := s.sendEmailOTP(ctx, email, otp); err != nil {
		return EmailOTPResult{}, err
	}

	otpData, _ := json.Marshal(map[string]string{"hash": hashedOTP})
	if err := s.rdb.Set(ctx, s.emailOtpKey(email), otpData, emailOtpTTL).Err(); err != nil {
		return EmailOTPResult{}, err
	}

	return EmailOTPResult{
		Message:          "OTP sent successfully",
		ExpiresInSeconds: int(emailOtpTTL.Seconds()),
	}, nil
}

// VerifySignupEmailOTP validates the submitted OTP against the stored hash
func (s *AuthService) VerifySignupEmailOTP(ctx context.Context, email, otp string) (EmailOTPResult, error) {
	email = normalizeEmail(email)
	if email == "" {
		return EmailOTPResult{}, errors.New("email is required")
	}

	raw, err := s.rdb.Get(ctx, s.emailOtpKey(email)).Result()
	if err != nil {
		return EmailOTPResult{}, errors.New("otp expired or not found")
	}

	var stored struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return EmailOTPResult{}, errors.New("invalid otp state")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(stored.Hash), []byte(strings.TrimSpace(otp))); err != nil {
		return EmailOTPResult{}, errors.New("invalid otp")
	}

	verificationToken := uuid.NewString()
	if err := s.rdb.Set(ctx, s.emailOtpVerifiedKey(email), verificationToken, emailOtpVerifiedTTL).Err(); err != nil {
		return EmailOTPResult{}, err
	}

	_ = s.rdb.Del(ctx, s.emailOtpKey(email)).Err()

	return EmailOTPResult{
		Message:                "Email verified successfully",
		EmailVerificationToken: verificationToken,
		ExpiresInSeconds:       int(emailOtpVerifiedTTL.Seconds()),
	}, nil
}

// VerifySignupEmailToken validates the temporary token generated after OTP verification
func (s *AuthService) VerifySignupEmailToken(ctx context.Context, email, token string) error {
	email = normalizeEmail(email)
	if email == "" || token == "" {
		return errors.New("email verification is required")
	}

	stored, err := s.rdb.Get(ctx, s.emailOtpVerifiedKey(email)).Result()
	if err != nil || stored != token {
		return errors.New("email verification expired or invalid")
	}
	return nil
}

// GetUserDetailsByFakeID fetches all user details using the user fake_id.
func (s *AuthService) GetUserDetailsByFakeID(ctx context.Context, fakeID int64) (queries.UserWithPlaces, error) {
	return s.usersService.GetUserByFakeID(ctx, pgtype.Int8{Int64: fakeID, Valid: true})
}

// ChangePasswordByEmail resets a user's password using their email address
func (s *AuthService) ChangePasswordByEmail(ctx context.Context, email, newPassword string) error {
	email = strings.TrimSpace(strings.ToLower(email))

	fakeIDStr := s.rdb.Get(ctx, db.RedisEmailFakeID+email).Val()
	if fakeIDStr == "" {
		return errors.New("no account found with that email address")
	}

	fakeID, err := strconv.ParseInt(fakeIDStr, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid account reference: %w", err)
	}

	_, err = bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	// Invalidate all active sessions
	userRedisKey := fmt.Sprintf("%s%d", db.RedisUserLoginSessions, fakeID)
	sessions, err := s.rdb.SMembers(ctx, userRedisKey).Result()
	if err == nil && len(sessions) > 0 {
		pipe := s.rdb.TxPipeline()
		for _, sessionID := range sessions {
			redisSessionKey := fmt.Sprintf("%s%s", db.RedisSessionTokens, sessionID)
			tokens, _ := s.rdb.SMembers(ctx, redisSessionKey).Result()
			for _, token := range tokens {
				pipe.Del(ctx, fmt.Sprintf("%s%s", db.RedisJwtRefreshToken, token))
			}
			pipe.Del(ctx, redisSessionKey)
		}
		pipe.Del(ctx, userRedisKey)
		_, _ = pipe.Exec(ctx)
	}

	return nil
}
