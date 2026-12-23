-- Each private case belongs to one member and one scope. Never pass this
-- object to logDecision. Public log entries contain only numeric categories.
local function cardRead(p,id)
    local raw = redis.call('GET',p..'card:'..id)
    if raw then return cjson.decode(raw) end
end
local function cardSave(p,c)
    redis.call('SET',p..'card:'..c.id,cjson.encode(c))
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
    call('ZREM',p..'cases:'..suffix,c.id)
    call('ZREM',p..'cards:'..c.name,c.id)
    call('ZREM',p..'card-purge',c.id)
    if c.item and tonumber(call('HGET',p..'i:'..c.item,'card')) == c.id then
        call('HDEL',p..'i:'..c.item,'card')
    end
    call('DEL',p..'card:'..c.id)
end
