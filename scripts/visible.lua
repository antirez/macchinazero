local function visible(p,k)
    if redis.call('HGET',k,'status') ~= 'live' then return false end
    local root = p..'i:'..redis.call('HGET',k,'root')
    local status = redis.call('HGET',root,'status')
    local author = redis.call('HGET',k,'author')
    if not author or not (string.match(author,'^ghost%-') or redis.call('HGET',p..'u:'..author,'created')) then return false end
    return status == 'live' or status == 'discussion'
end
