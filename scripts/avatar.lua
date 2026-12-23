local p,op,actor,name,art,expected,caption,default = unpack(ARGV)
local call = redis.call
local key,draft = p..'u:'..name,p..'avatar-draft:'..name
if call('HEXISTS',key,'created') == 0 then return '!Unknown member.' end
local locked = call('HEXISTS',key,'avatar_locked') == 1
local current = call('HGET',key,'avatar') or ''
local conflict = '!The avatar or draft changed. Reload the page and try again.'

if op == 'save' or op == 'publish' then
    if actor ~= name or locked then return '!Avatar editing is disabled.' end
    local now = call('TIME')[1]
    if barred(p,name,'',now) then return restriction end
    -- A drawing can return to the same pixels after a moderation lock or
    -- another tab's edits. Compare revisions instead of comparing pixels.
    if (call('HGET',key,'avatar_version') or '0') ~= expected then return conflict end
    local published = current ~= '' and current or default
    if op == 'publish' and published == art then return '!This avatar is already public.' end
    if op == 'save' and (call('GET',draft) or published) == art then return 'ok' end

    local rate = p..'avatar-saves:'..actor
    local changes = call('INCR',rate)
    if changes == 1 then call('EXPIRE',rate,60) end
    if changes > 12 then return '!Too many avatar changes. Try again in a minute.' end
    if op == 'save' then
        if art == published then call('DEL',draft)
        else call('SET',draft,art) end
    else
        publishDrawing(p,name,now,art,caption,false)
        if art == default then call('HDEL',key,'avatar')
        else call('HSET',key,'avatar',art) end
        call('DEL',draft)
    end
else
    if not siteAdmin(p..'u:'..actor) or actor == name then return '!Moderator access required.' end
    -- Moderators only see the public drawing, never the draft.
    if current ~= expected then return conflict end
    if op == 'lock' and current ~= '' then
        local id = call('HGET',key,'avatar_story')
        if id then removeDrawing(p,id,tonumber(call('TIME')[1])) end
        call('HDEL',key,'avatar','avatar_story')
        call('DEL',draft)
        call('HSET',key,'avatar_locked',1)
        call('INCR',p..'revision')
    elseif op == 'unlock' and locked then
        call('HDEL',key,'avatar_locked')
    else
        return '!Invalid avatar action.'
    end
end
call('HINCRBY',key,'avatar_version',1)
return 'ok'
