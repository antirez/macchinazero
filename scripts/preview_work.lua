-- One descending scan of the original item IDs. New comments schedule
-- just their own discussion, with a descending publication sequence.
-- A batch is acknowledged only after fetching, so a restart can repeat it.
local p, op = ARGV[1], ARGV[2]
local call = redis.call
local history, active = p..'upgrade:previews', p..'preview-active'
if op == 'start' then
    call('SET',history,call('GET',p..'seq') or '0','NX')
    return 'ok'
end
if op == 'done' then
    local root, cursor, after = ARGV[3], ARGV[4], ARGV[5]
    if root == '0' then
        if call('GET',history) == cursor then call('SET',history,after) end
    elseif call('ZSCORE',active,root) == cursor then
        if after == '0' then call('ZREM',active,root)
        else call('ZADD',active,after,root) end
    end
    return 'ok'
end

local limit = tonumber(ARGV[3])
local current = call('ZRANGE',active,0,0,'WITHSCORES')
if #current > 0 then
    local root, cursor = current[1], current[2]
    local rows = call('ZREVRANGEBYSCORE',p..'thread:'..root,cursor,0,'WITHSCORES','LIMIT',0,limit)
    local after = #rows == limit*2 and tonumber(rows[#rows])-1 or 0
    local batch = {root,cursor,after}
    local function include(id)
        local key = p..'i:'..id
        local links = call('HGET',key,'smart_links')
        if links and visible(p,key) then
            batch[#batch+1] = id
            batch[#batch+1] = links
        end
    end
    if after == 0 then include(root) end
    for i=1,#rows,2 do include(rows[i]) end
    return batch
end

local cursor = tonumber(call('GET',history) or 0)
if cursor == 0 then return {} end
local after = math.max(0,cursor-limit)
local batch = {0,cursor,after}
for n=cursor,after+1,-1 do
    if visible(p,p..'i:'..n) then batch[#batch+1] = n end
end
return batch
