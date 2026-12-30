-- The original operator flag is effective only on site founders.
-- Community appointments never touch either of these fields.
local function siteAdmin(account)
    return redis.call('HGET',account,'mod') == '1'
       and redis.call('HGET',account,'founder') == '1'
end

local function moderates(account,sub)
    return siteAdmin(account) or redis.call('HEXISTS',account,'mod:') == 1 or (sub and redis.call('HEXISTS',account,'mod:'..sub) == 1)
end

-- Only active, indexed Home founders form the Home electorate. A Home
-- appointment or a community's founding credit confers no site vote.
local function siteFounders(p)
    if redis.call('ZCARD',p..'site-founders') > 64 then return {} end
    local names = {}
    for _,name in ipairs(redis.call('ZRANGE',p..'site-founders',0,63)) do
        if siteAdmin(p..'u:'..name) then names[#names+1] = name end
    end
    return names
end

-- Moderation travels with Home moderators. A vote never travels with it.
local function electorate(p,sub)
    if sub == '' then return siteFounders(p) end
    if redis.call('ZCARD',p..'team:'..sub) > 101 then return {} end
    local names = {}
    for _,name in ipairs(redis.call('ZRANGE',p..'team:'..sub,0,100)) do
        if redis.call('HGET',p..'u:'..name,'mod:'..sub) == 'founder' then
            names[#names+1] = name
        end
    end
    return names
end

local function includes(names,user)
    for _,name in ipairs(names) do
        if name == user then return true end
    end
    return false
end
