-- Only the public credential record and a digest-to-account index are
-- persistent. An outstanding enrollment cannot outlive a change to the set.
local p, op, name, key, version, sid, id, previous, record, limit = unpack(ARGV)
local call = redis.call
local user, keys, owners = p..'u:'..name, p..'passkeys:'..name, p..'passkey-owners'
local stale = '!Passkey verification failed. Please try again.'
if not activeSession(p,name,sid) or call('HGET',user,'key') ~= key
    or (call('HGET',user,'passkey_version') or '') ~= version then
    return stale
end
if op == 'add' then
    if call('HLEN',keys) >= tonumber(limit) then return '!Remove a passkey before adding another.' end
    if call('HSETNX',owners,id,name) == 0 then return '!That passkey is already registered.' end
    call('HSET',keys,id,record)
elseif op == 'remove' or op == 'rename' or op == 'use' then
    if call('HGET',keys,id) ~= previous then return stale end
    if op == 'remove' then
        call('HDEL',keys,id)
        call('HDEL',owners,id)
    else
        call('HSET',keys,id,record)
        if op == 'use' then return 'ok' end
    end
else
    return stale
end
call('HSET',user,'passkeys',call('HLEN',keys))
call('HINCRBY',user,'passkey_version',1)
return 'ok'
