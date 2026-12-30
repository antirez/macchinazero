-- Compare the version shown to the moderator and editor under the same
-- lock as the update. A stale browser cannot restore a moderated link.
local p, op, actor, name, bio, website, version = unpack(ARGV)
local call, key = redis.call, p..'u:'..name
if not call('HGET',key,'created') then return '!Unknown member.' end
if (call('HGET',key,'profile_version') or '0') ~= version then
    return '!The profile changed. Reload the page and try again.'
end
local locked = call('HGET',key,'profile_locked')
if op == 'save' then
    if website..bio ~= '' and tonumber(call('HGET',key,'blocked:') or 0)>tonumber(call('TIME')[1]) then return '!Profile editing is suspended.' end
    if actor ~= name or locked then return '!Profile editing is disabled.' end
    local rate = p..'profile-saves:'..actor
    local n = call('INCR',rate)
    if n == 1 then call('EXPIRE',rate,60) end
    if n > 12 then return '!Give it a minute before editing again.' end
    call('HSET',key,'bio',bio,'website',website)
elseif actor == name or not siteAdmin(p..'u:'..actor) then
    return '!Moderator access required.'
elseif op == 'lock' and not locked then
    call('HDEL',key,'bio','website')
    call('HSET',key,'profile_locked',1)
elseif op == 'unlock' and locked then
    call('HDEL',key,'profile_locked')
else
    return '!Invalid profile action.'
end
call('HINCRBY',key,'profile_version',1)
return 'ok'
