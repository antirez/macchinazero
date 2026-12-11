local p, call = ARGV[1], redis.call
local progress = p..'children:upgrade'
local cursor = call('GET',progress)
if cursor == 'done' then return cursor end
local last = tonumber(cursor or call('GET',p..'seq') or 0)
local next = math.max(0,last-128)
for n=last,next+1,-1 do
    local id = tostring(n)
    local root, parent, seq = unpack(call('HMGET',p..'i:'..id,'root','parent','seq'))
    if seq and root and parent and id ~= root and parent ~= root then
        call('ZADD',p..'children:'..parent,seq,id)
    end
end
local result = next == 0 and 'done' or tostring(next)
call('SET',progress,result)
return result
