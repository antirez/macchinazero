-- A device occupies one index slot, including during a cookie handoff.
-- Revoke its unacknowledged predecessor along with the active token.
local function dropSession(p,id)
    local prefix = p..'session:'
    local record = redis.call('GET',prefix..id)
    local previous = record and string.match(record,'|(%x+)$')
    if previous then redis.call('DEL',prefix..previous) end
    redis.call('DEL',prefix..id)
end

local function revokeSessions(p,name)
    local key = p..'sessions:'..name
    for _,id in ipairs(redis.call('ZRANGE',key,0,-1)) do dropSession(p,id) end
    redis.call('DEL',key)
end
