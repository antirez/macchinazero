-- Each private case belongs to one member and one scope. Never pass this
-- object to logDecision. Public log entries contain only numeric categories.
local function cardRead(p,id)
    local raw = redis.call('GET',p..'card:'..id)
    if raw then return cjson.decode(raw) end
end
local function cardSave(p,c)
    redis.call('SET',p..'card:'..c.id,cjson.encode(c))
end
local function cardStatus(p,sub,name,now)
    local warnings = redis.call('ZRANGEBYSCORE',p..'yellow:'..sub..':'..name,'('..now,'+inf','LIMIT',0,2)
    local ban = tonumber(redis.call('HGET',p..'u:'..name,'blocked:'..sub) or 0)
    return warnings,ban > now and ban or 0
end
local function cardIndexScope(p,c)
    if c.sub ~= '' then redis.call('ZADD',p..'card-scopes:'..c.name,'GT',c.id,c.sub) end
end
local function cardUnqueue(p,c)
    redis.call('ZREM',p..'appeals',c.id)
    redis.call('ZREM',p..'appeals:'..c.sub,c.id)
end
local function cardUnblock(p,c)
    local call = redis.call
    if tonumber(call('ZSCORE',p..'banned:'..c.sub,c.name)) == c.id then
        call('HDEL',p..'u:'..c.name,'blocked:'..c.sub)
        call('ZREM',p..'banned:'..c.sub,c.name)
    end
    call('ZREM',p..'card-due',c.id)
end
local function cardErase(p,c)
    local call = redis.call
    local suffix = c.sub..':'..c.name
    cardUnqueue(p,c)
    cardUnblock(p,c)
    call('ZREM',p..'yellow:'..suffix,c.id)
    local history = p..'cases:'..suffix
    call('ZREM',history,c.id)
    if c.sub ~= '' then
        local latest = call('ZREVRANGE',history,0,0)[1]
        if latest then call('ZADD',p..'card-scopes:'..c.name,latest,c.sub)
        else call('ZREM',p..'card-scopes:'..c.name,c.sub) end
    end
    call('ZREM',p..'cards:'..c.name,c.id)
    call('ZREM',p..'card-purge',c.id)
    if c.item and tonumber(call('HGET',p..'i:'..c.item,'card')) == c.id then
        call('HDEL',p..'i:'..c.item,'card')
    end
    call('DEL',p..'card:'..c.id)
end
