-- A revoked account has no profile or inbox. For a retention job,
-- keep its live posts available until the worker replaces the bylines.
local function visibleAuthor(p,k)
    local call = redis.call
    local author = call('HGET',k,'author')
    if not author then return false end
    if string.match(author,'^ghost%-') or call('HGET',p..'u:'..author,'created') then return true end
    if call('HEXISTS',k,'drawing') == 1 then return false end
    local scope = call('HGET',p..'erase:'..author,'comments')
    return scope == 'posts' or (scope == 'stories' and
        (p..'i:'..call('HGET',k,'root') == k or call('HGET',k,'archive') == '1'))
end

local function visible(p,k)
    if redis.call('HGET',k,'status') ~= 'live' then return false end
    local root = p..'i:'..redis.call('HGET',k,'root')
    local status = redis.call('HGET',root,'status')
    if not visibleAuthor(p,k) then return false end
    return status == 'live' or status == 'discussion'
end
