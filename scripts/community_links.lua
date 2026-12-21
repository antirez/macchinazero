-- Resolve public links at publish/edit time, independently of the inbox.
-- An active proposal has a community page too. Ignore expired proposals
-- even when the background sweep hasn't run yet.
local function setCommunityLinks(p,item,now,names)
    local links = {}
    for sub in string.gmatch(names or '', '%S+') do
        local opened = redis.call('ZSCORE',p..'subs',sub)
        local started = not opened and redis.call('ZSCORE',p..'proposals',sub)
        if opened or (started and tonumber(started) > now-proposalLifetime) then
            links[#links+1] = sub
        end
    end
    if #links > 0 then redis.call('HSET',item,'community_tags',table.concat(links,' '))
    else redis.call('HDEL',item,'community_tags') end
end
