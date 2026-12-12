-- Populate the directory once without changing opening dates in subs.
local call, p = redis.call, ARGV[1]
local progress = p..'directory:upgrade'
local start = call('GET',progress) or '0'
if start == 'done' then return start end

-- Move outstanding three-person proposals to the new default. Leave
-- custom targets alone. Require a reload before spending on changed terms.
if start == '0' and ARGV[2] == '9' then
    for _,sub in ipairs(call('ZRANGE',p..'proposals',0,99)) do
        if call('HGET',p..'quorum',sub) == '2' then
            call('HSET',p..'quorum',sub,9)
            call('HSET',p..'proposal-versions',sub,call('INCR',p..'proposal-seq'))
        end
    end
end

local rows = call('ZRANGE',p..'subs',start,tonumber(start)+31,'WITHSCORES')
for i=1,#rows,2 do
    local sub, opened = rows[i], tonumber(rows[i+1])
    local id = call('ZREVRANGE',p..'new:'..sub,0,0)[1]
    local posted = id and call('HGET',p..'i:'..id,'time')
    call('ZADD',p..'directory','GT',math.max(opened,tonumber(posted) or 0),sub)
end
local next = #rows == 64 and tostring(tonumber(start)+32) or 'done'
call('SET',progress,next)
return next
