-- Messages are never posts. The only reader is the configured operator.
-- Bound both the mailbox and how long each private message can survive.
local p, op, now, owner, actor, id, contact, text = unpack(ARGV)
local call, queue = redis.call, p..'privacy'
if owner == '' or call('HGET',p..'u:'..owner,'mod') ~= '1' then
    return '!The privacy inbox is unavailable. Please try again later.'
end
local ttl = 30*86400
for _,old in ipairs(call('ZRANGEBYSCORE',queue,'-inf',tonumber(now)-ttl)) do
    call('ZREM',queue,old)
end
if op == 'send' then
    if call('ZCARD',queue) >= 128 then return '!The privacy inbox is full. Please try again later.' end
    local rate = p..'contact-limit:'..actor
    local n = call('INCR',rate)
    if n == 1 then call('EXPIRE',rate,3600) end
    if n > 3 then return '!Please wait an hour before sending another request.' end
    local key = p..'private-note:'..id
    call('HSET',key,'contact',contact,'text',text)
    call('EXPIRE',key,ttl)
    call('ZADD',queue,now,id)
    call('EXPIRE',queue,ttl)
    return 'sent'
end
if actor ~= owner then return '!Operator access required.' end
if op == 'close' then
    if call('ZREM',queue,id) == 1 then call('DEL',p..'private-note:'..id) end
    return 'ok'
end
local notes = {}
for _,key in ipairs(call('ZREVRANGE',queue,0,127)) do
    local msg = p..'private-note:'..key
    local reply = call('HGET',msg,'contact')
    if reply then
        notes[#notes+1] = {key,call('ZSCORE',queue,key),reply,call('HGET',msg,'text')}
    end
end
return notes
