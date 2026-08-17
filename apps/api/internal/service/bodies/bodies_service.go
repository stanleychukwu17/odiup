package bodiesservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"odiup/api/internal/db"
	"odiup/api/internal/db/queries"

	"github.com/redis/go-redis/v9"
)

type BodiesService struct {
	queries *queries.Queries
	rdb     *redis.Client
}

func NewBodiesService(q *queries.Queries, rdb *redis.Client) *BodiesService {
	return &BodiesService{
		queries: q,
		rdb:     rdb,
	}
}

func (s *BodiesService) GetOccupations(ctx context.Context) ([]queries.Occupation, error) {
	return s.queries.GetOccupations(ctx)
}

// GetAllCountries retrieves a list of all countries, using a cached version if available.
func (s *BodiesService) GetAllCountries(ctx context.Context) ([]queries.CCountry, error) {
	type CountriesResponse struct {
		Countries []queries.CCountry `json:"countries"`
	}

	countries, err := s.rdb.Get(ctx, db.RedisCountriesAll).Result()
	switch err {
	case redis.Nil:
		dbCountries, err := s.queries.ListCountries(ctx)
		if err != nil {
			return nil, err
		}

		payload := CountriesResponse{
			Countries: dbCountries,
		}

		jsonData, _ := json.Marshal(payload)
		s.rdb.Set(ctx, db.RedisCountriesAll, jsonData, db.RedisFiveYearsTTL) // 5years TTL

		return dbCountries, nil
	case nil:
		var payload CountriesResponse
		err = json.Unmarshal([]byte(countries), &payload)
		return payload.Countries, nil
	default:
		return nil, err
	}
}

// GetStatesByCountryID retrieves a list of states for a given country ID, using a cached version if available.
func (s *BodiesService) GetStatesByCountryID(ctx context.Context, countryID int16) ([]queries.CState, error) {
	type StatesResponse struct {
		States []queries.CState `json:"states"`
	}

	redisKey := fmt.Sprintf("%s%d", db.RedisStatesByCountry, countryID)
	statesData, err := s.rdb.Get(ctx, redisKey).Result()
	switch err {
	case redis.Nil:
		dbStates, err := s.queries.GetStatesByCountryID(ctx, countryID)
		if err != nil {
			return nil, err
		}

		payload := StatesResponse{
			States: dbStates,
		}

		jsonData, _ := json.Marshal(payload)
		s.rdb.Set(ctx, redisKey, jsonData, db.RedisFiveYearsTTL) // 5years TTL

		return dbStates, nil
	case nil:
		var payload StatesResponse
		err = json.Unmarshal([]byte(statesData), &payload)
		return payload.States, nil
	default:
		return nil, err
	}
}

// GetCitiesByStateID retrieves a list of cities for a given state ID, using a cached version if available.
func (s *BodiesService) GetCitiesByStateID(ctx context.Context, stateID int16) ([]queries.CCity, error) {
	type CitiesResponse struct {
		Cities []queries.CCity `json:"cities"`
	}

	redisKey := fmt.Sprintf("%s%d", db.RedisCitiesByState, stateID)
	citiesData, err := s.rdb.Get(ctx, redisKey).Result()
	switch err {
	case redis.Nil:
		dbCities, err := s.queries.GetCitiesByStateID(ctx, stateID)
		if err != nil {
			return nil, err
		}

		payload := CitiesResponse{
			Cities: dbCities,
		}

		jsonData, _ := json.Marshal(payload)
		s.rdb.Set(ctx, redisKey, jsonData, db.RedisFiveYearsTTL) // 5years TTL

		return dbCities, nil
	case nil:
		var payload CitiesResponse
		err = json.Unmarshal([]byte(citiesData), &payload)
		return payload.Cities, nil
	default:
		return nil, err
	}
}

// function: check if the user country is valid
func (s *BodiesService) CheckCountry(ctx context.Context, country_id int16) (queries.CCountry, error) {
	redisCountryKey := fmt.Sprintf("%s%d", db.RedisEachCountry, country_id)

	// attempt to get country details from redis
	country_data, err := s.rdb.Get(ctx, redisCountryKey).Result()
	if err == nil {
		var country_dts queries.CCountry
		json.Unmarshal([]byte(country_data), &country_dts)
		if country_dts.ID > 0 {
			return country_dts, nil
		}
	}

	// get country details from db
	country_dts, _ := s.queries.GetCountryByID(ctx, country_id)
	if country_dts.ID > 0 {
		jsonBytes, _ := json.Marshal(country_dts)
		s.rdb.Set(ctx, redisCountryKey, jsonBytes, 0)
		return country_dts, nil
	}

	return queries.CCountry{}, errors.New("invalid country ID")
}

// function: check if the state is valid
func (s *BodiesService) CheckState(ctx context.Context, country_id, state_id int16) (queries.CState, error) {
	redisStateKey := fmt.Sprintf("%s%d", db.RedisEachState, state_id)

	// get state details from redis
	state_data, err := s.rdb.Get(ctx, redisStateKey).Result()
	if err == nil {
		var state_dts queries.CState
		json.Unmarshal([]byte(state_data), &state_dts)
		if state_dts.ID > 0 {
			return state_dts, nil
		}
	}

	// get state details from db
	state_dts, _ := s.queries.GetStateByID(ctx, queries.GetStateByIDParams{
		ID:        state_id,
		CountryID: country_id,
	})
	if state_dts.ID > 0 {
		// save to redis
		state_data, _ := json.Marshal(state_dts)
		s.rdb.Set(ctx, redisStateKey, state_data, db.RedisFiveYearsTTL) // expires in 5years

		return state_dts, nil
	}
	return queries.CState{}, fmt.Errorf("invalid state ID")
}

// function: check if the city is valid
func (s *BodiesService) CheckCity(ctx context.Context, state_id int16, city_id int32) (queries.CCity, error) {
	redisCityKey := fmt.Sprintf("%s%d", db.RedisEachCity, city_id)

	// get city details from redis
	city_data, err := s.rdb.Get(ctx, redisCityKey).Result()
	if err == nil {
		var city_dts queries.CCity
		json.Unmarshal([]byte(city_data), &city_dts)
		if city_dts.ID > 0 {
			return city_dts, nil
		}
	}

	// get city details from db
	city_dts, _ := s.queries.GetCityByID(ctx, queries.GetCityByIDParams{
		ID:      city_id,
		StateID: state_id,
	})
	if city_dts.ID > 0 {
		// save to redis
		city_data, _ := json.Marshal(city_dts)
		s.rdb.Set(ctx, redisCityKey, city_data, db.RedisFiveYearsTTL) // expires in 5years

		return city_dts, nil
	}

	return queries.CCity{}, fmt.Errorf("invalid city ID")
}

// GetLocationNames retrieves the country, state, and city names based on their IDs using caching.
func (s *BodiesService) GetLocationNames(ctx context.Context, countryID, stateID int16, cityID int32) (string, string, string) {
	var countryName, stateName, cityName string

	if countryID > 0 {
		if countryData, err := s.CheckCountry(ctx, countryID); err == nil {
			countryName = countryData.Name
		}
	}

	if countryID > 0 && stateID > 0 {
		if stateData, err := s.CheckState(ctx, countryID, stateID); err == nil {
			stateName = stateData.Name
		}
	}

	if stateID > 0 && cityID > 0 {
		if cityData, err := s.CheckCity(ctx, stateID, cityID); err == nil {
			cityName = cityData.Name
		}
	}

	return countryName, stateName, cityName
}
