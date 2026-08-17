-- name: GetCountryByID :one
SELECT * FROM c_countries
WHERE id = $1 LIMIT 1;

-- name: GetStateByID :one
SELECT * FROM c_states
WHERE country_id = $1 AND id = $2 LIMIT 1;

-- name: GetCityByID :one
SELECT * FROM c_cities
WHERE state_id = $1 AND id = $2 LIMIT 1;

-- name: ListCountries :many
SELECT * FROM c_countries
ORDER BY name ASC;

-- name: GetStatesByCountryID :many
SELECT * FROM c_states
WHERE country_id = $1
ORDER BY name ASC;

-- name: GetCitiesByStateID :many
SELECT * FROM c_cities
WHERE state_id = $1
ORDER BY name ASC;

-- name: ListRegions :many
SELECT * FROM c_regions
ORDER BY name ASC;

-- name: GetRegionByID :one
SELECT * FROM c_regions
WHERE id = $1 LIMIT 1;

-- name: ListSubregions :many
SELECT * FROM c_subregions
WHERE region_id = $1
ORDER BY name ASC;

-- name: GetSubregionByID :one
SELECT * FROM c_subregions
WHERE id = $1 LIMIT 1;

-- name: ListNigeriaZones :many
SELECT * FROM c_zones_nigeria
ORDER BY name ASC;

-- name: GetNigeriaZoneByID :one
SELECT * FROM c_zones_nigeria
WHERE id = $1 LIMIT 1;
