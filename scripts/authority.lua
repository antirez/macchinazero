-- The original operator flag is effective only on site founders.
-- Community appointments never touch either of these fields.
local function siteAdmin(account)
    return redis.call('HGET',account,'mod') == '1'
       and redis.call('HGET',account,'founder') == '1'
end

local function moderates(account,sub)
    return siteAdmin(account) or (sub and redis.call('HEXISTS',account,'mod:'..sub) == 1)
end
