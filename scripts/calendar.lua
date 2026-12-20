-- Go resolves IANA rules for this event. Check the worker's location before
-- any write and remove the suffix to preserve variable-length script inputs.
local dayStart = tonumber(table.remove(ARGV))
local civilDay = tonumber(table.remove(ARGV))
local zone = table.remove(ARGV)
local calendar = redis.call('MGET',ARGV[1]..'timezone',ARGV[1]..'day-shift')
local zoneName = calendar[1] or 'UTC'
if zone ~= zoneName then return '@timezone:'..zoneName end
local siteDay = civilDay + tonumber(calendar[2] or 0)
-- The date in the key enforces expiry. Keep counters across long days,
-- including a zone change that moves the next midnight later.
local dailyTTL = 2*86400
