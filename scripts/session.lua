-- Keep only digests of session secrets. A monotonic sequence orders logins
-- even when several devices sign in during the same second.
local p, op, name, id, key, generation, ttl, csrf, renewAt = unpack(ARGV)
local call = redis.call
local sessions = p..'sessions:'..name
local prefix = p..'session:'
if op == 'logout' then
    local current = call('GET',prefix..id)
    if current and string.sub(current,1,1) == '>' then
        call('DEL',prefix..id)
        id = string.sub(current,2)
    end
    call('ZREM',sessions,id)
    dropSession(p,id)
    return 'ok'
end
if call('HGET',p..'u:'..name,'key') ~= key then
    return '!Your access key changed. Log in again.'
end
if op == 'logout-all' then
    revokeSessions(p,name)
    return 'ok'
end
if op == 'confirm' then
    -- Only the first request with the replacement cookie starts the
    -- overlap timer. A lost Set-Cookie response must not strand the reader.
    local raw = call('GET',prefix..id)
    local active,previous = string.match(raw or '','^(.+)|(%x+)$')
    if previous then
        if call('TTL',prefix..previous) > 120 then call('EXPIRE',prefix..previous,120) end
        call('SET',prefix..id,active,'KEEPTTL')
    end
    return 'ok'
end
local record = name..':'..generation..':'..csrf..':'..renewAt
if op == 'renew' then
    local nextID = ARGV[10]
    -- Preserve login order and never allocate a ninth slot. Revocation
    -- between page rendering and this transaction must win.
    local current = call('GET',prefix..id)
    if current == '>'..nextID then
        -- A retry can arrive days after a dropped response. Give the
        -- replacement its full lifetime without extending the old cookie.
        local replacement = call('GET',prefix..nextID)
        if not replacement or string.sub(replacement,1,1) == '>' then return 'gone' end
        if string.find(replacement,'|',1,true) then
            call('SET',prefix..nextID,record..'|'..id,'EX',ttl)
            call('EXPIRE',sessions,ttl)
        end
        return 'ok'
    end
    local score = call('ZSCORE',sessions,id)
    if not score or not current or string.sub(current,1,1) == '>' then return 'gone' end
    call('SET',prefix..nextID,record..'|'..id,'EX',ttl)
    call('ZADD',sessions,score,nextID)
    call('EXPIRE',sessions,ttl)
    call('ZREM',sessions,id)
    -- Do not extend the predecessor beyond its original lifetime.
    call('SET',prefix..id,'>'..nextID,'KEEPTTL')
    return 'ok'
end
if op ~= 'login' then return '!Unknown session operation.' end
local fingerprint, previous, updated = ARGV[10], ARGV[11], ARGV[12]
local keys = p..'passkeys:'..name
-- A passkey removal between signature validation and sign-in must win.
if fingerprint and call('HGET',keys,fingerprint) ~= previous then
    return '!Passkey verification failed. Please try again.'
end
-- Allocate the sequence before writing any session. Redis script
-- errors do not roll back commands that have already succeeded.
local sequence = call('INCR',p..'session-seq')
if fingerprint then call('HSET',keys,fingerprint,updated) end
-- Active devices keep the index alive even when other cookies expire.
-- Reclaim those slots before evicting an older, still active device.
if call('ZCARD',sessions) >= 8 then
    for _,old in ipairs(call('ZRANGE',sessions,0,-1)) do
        if call('EXISTS',prefix..old) == 0 then call('ZREM',sessions,old) end
    end
end
call('ZADD',sessions,sequence,id)
call('SET',prefix..id,record,'EX',ttl)
call('EXPIRE',sessions,ttl)
if call('ZCARD',sessions) > 8 then
    for _,old in ipairs(call('ZRANGE',sessions,0,-9)) do
        dropSession(p,old)
        call('ZREM',sessions,old)
    end
end
return 'ok'
