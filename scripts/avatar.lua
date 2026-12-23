-- Compare the drawing seen by the editor or moderator before replacing it.
-- A stale tab must never overwrite a change or undo a moderator's decision.
local p, op, actor, name, art, previous = unpack(ARGV)
local call = redis.call
local key = p..'u:'..name
if call('HEXISTS',key,'created') == 0 then return '!Unknown member.' end
local locked = call('HEXISTS',key,'avatar_locked') == 1
if op == 'save' then
    if art ~= '' and tonumber(call('HGET',key,'blocked:') or 0)>tonumber(call('TIME')[1]) then return '!Avatar editing is suspended.' end
    if actor ~= name or locked then return '!Avatar editing is disabled.' end
else
    if not siteAdmin(p..'u:'..actor) or actor == name then
        return '!Moderator access required.'
    end
end
local current = call('HGET',key,'avatar') or ''
if current ~= previous then return '!The avatar changed. Reload the page and try again.' end
if op == 'save' then
    if current == art then return 'ok' end
    local rate = p..'avatar-saves:'..actor
    local changes = call('INCR',rate)
    if changes == 1 then call('EXPIRE',rate,60) end
    if changes > 12 then return '!Too many avatar changes. Try again in a minute.' end
    if art == '' then
        call('HDEL',key,'avatar')
    else
        call('HSET',key,'avatar',art)
    end
elseif op == 'lock' and current ~= '' then
    call('HDEL',key,'avatar')
    call('HSET',key,'avatar_locked',1)
elseif op == 'unlock' and locked then
    call('HDEL',key,'avatar_locked')
else
    return '!Invalid avatar action.'
end
-- Guest pages can show the previous drawing for up to five seconds.
-- Only a moderator's removal needs immediate eviction across workers.
if op == 'lock' then call('INCR',p..'revision') end
return 'ok'
