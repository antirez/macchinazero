-- Keep today's allowance when an edit crosses a date boundary. Only the
-- next local midnight advances counters, without scanning any accounts.
local p,actor,now,name,previous,delta = unpack(ARGV)
local key = p..'timezone'
local old = redis.call('GET',key)
if actor == '' then
    if old then return 'ok' end
elseif not siteAdmin(p..'u:'..actor) then
    return '!Only Home founders can change the site time zone.'
elseif (old or 'UTC') ~= previous then
    return '!The site time zone changed. Please try again.'
end
if old ~= name then
    redis.call('SET',key,name)
    if delta ~= '0' then redis.call('INCRBY',p..'day-shift',delta) end
    if (old or 'UTC') ~= name then
        redis.call('INCR',p..'revision')
        if actor ~= '' then logDecision(p,'',now,actor,'timezone',name) end
    end
end
return 'ok'
