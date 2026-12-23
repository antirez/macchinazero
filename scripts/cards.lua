-- Decide against the same snapshot the moderator confirmed. All role,
-- placement, duplicate and deadline checks run before issuing a card.
local p,op,now,actor,sub,name,raw = unpack(ARGV)
local call = redis.call
now = tonumber(now)
local day,forever = 86400,253402300800
local keep = 190*day
-- Keep recent pages full even when the background tick is late.
local function expireBans()
    for _,id in ipairs(call('ZRANGEBYSCORE',p..'card-due','-inf',now,'LIMIT',0,32)) do
        local c = cardRead(p,id)
        if c then cardUnblock(p,c) else call('ZREM',p..'card-due',id) end
    end
end
if op == 'clean' then
    expireBans()
    for _,id in ipairs(call('ZRANGEBYSCORE',p..'card-purge','-inf',now,'LIMIT',0,32)) do
        local c = cardRead(p,id)
        if c then cardErase(p,c) else call('ZREM',p..'card-purge',id) end
    end
    return 'ok'
end

local who = p..'u:'..actor
local user = p..'u:'..name
local serial = tonumber(call('HGET',who,'serial'))
if not serial then return '!Sign in again.' end
if op == 'ack' then
    if call('HGET',who,'card_notice') == raw then call('HDEL',who,'card_notice') end
    return 'ok'
end
local mine = op == 'mine' or op == 'appeal'
local home = moderates(who,'')
if mine then
    if name ~= actor then return '!Private notice.' end
elseif not moderates(who,sub) or barred(p,actor,sub,now) then
    return '!Moderator access required.'
end
if sub ~= '' and not call('ZSCORE',p..'subs',sub) then return '!Unknown community.' end

local suffix = sub..':'..name
local history, yellow = p..'cases:'..suffix,p..'yellow:'..suffix
local function current()
    local warnings = call('ZRANGEBYSCORE',yellow,'('..now,'+inf','LIMIT',0,2)
    local ban = tonumber(call('HGET',user,'blocked:'..sub) or 0)
    if ban <= now then ban = 0 end
    local last = call('ZREVRANGE',history,0,0)[1] or '0'
    return warnings,ban,last..':'..ban..':'..table.concat(warnings,',')
end
local function list(key,bans)
    local first,count = tonumber(raw),tonumber(ARGV[8])
    local ids
    if bans then ids = call('ZREVRANGE',key,first,first+count,'WITHSCORES')
    else ids = call('ZREVRANGE',key,first,first+count) end
    local rows = {}
    local step = bans and 2 or 1
    for i=step,math.min(#ids,count*step),step do
        local c = cardRead(p,ids[i])
        if c and call('HEXISTS',p..'u:'..c.name,'created') == 1
            and (mine and c.name == actor or not mine and (c.sub == sub or (op == 'allappeals' and home and not barred(p,actor,c.sub,now))))
            and (not bans or c.expires > now and not c.revoked) then
            rows[#rows+1] = c
        end
    end
    local out = {more=#ids>count*step}
    if #rows > 0 then out.rows = rows end
    if op == 'member' then
        local warnings,ban,state = current()
        out.warnings,out.ban,out.state = #warnings,ban,state
    end
    return cjson.encode(out)
end
if op == 'banned' then
    expireBans()
    return list(p..'banned:'..sub,true)
end
if op == 'allappeals' and home then return list(p..'appeals',false) end
if op == 'appeals' then return list(p..'appeals:'..sub,false) end
if op == 'mine' then return list(p..'cards:'..name,false) end
if not call('HGET',user,'created') then return '!Member unavailable.' end
if op == 'member' then return list(history,false) end

local entry = cjson.decode(raw)
local function notify()
    call('HSET',user,'card_notice',call('INCR',p..'card-notice-seq'))
end
local function log(action,c)
    logDecision(p,sub,now-now%3600,actor,action,c.reason,c.expires == forever and 0 or c.expires-c.time)
end
-- Resolve room state before making any changes. The room script already
-- removes missing seats from filling teams and revalidates everyone before
-- charging a full room. A running room consumes the mask with its next save.
local function planSeat()
    local base = p..'miniere:1:'
    local seat = base..'seat:'..name
    local room = call('GET',seat)
    if not room then return end
    local key = base..'game:'..room
    local rev,done,a,b,names,kicks = unpack(call('HMGET',key,'rev','done','a','b','names','kicks'))
    if not rev or rev == '-1' or done or (not names and (not a or not b or b == '')) then
        local waiting = call('GET',base..'waiting') == name
        return function()
            call('DEL',seat)
            if waiting then call('DEL',base..'waiting') end
        end
    end
    local bitno = 1
    for member in string.gmatch(names or (a..','..b),'[^,]+') do
        if member == name then
            local mask = bit.bor(tonumber(kicks or 0),bitno)
            return function() call('HSET',key,'kicks',mask) end
        end
        bitno = bitno*2
    end
end

if op == 'issue' then
    if actor == name or siteAdmin(user) or (not siteAdmin(who) and moderates(user,'')) or
       (not home and moderates(user,sub)) then
        return '!This member is protected. Ask a Home founder to review staff conduct.'
    end
    local warnings,ban,state = current()
    if state ~= entry.State then return '!The card history changed. Review it again.' end
    if ban > 0 then return '!This member is already suspended here.' end
    local item
    if entry.Item > 0 then
        item = p..'i:'..entry.Item
        local by,scope,version,status = unpack(call('HMGET',item,'author','sub','version','status'))
        if scope ~= sub or by ~= name or tonumber(version or 0) ~= entry.Version
            or (status ~= 'live' and status ~= 'removed') then
            return '!The contribution changed. Review it again.'
        end
        if call('HEXISTS',item,'card') == 1 then return '!A card already covers this contribution.' end
    end
    local c = {name=name,sub=sub,by=serial,time=now,reason=entry.Reason,note=entry.Note,kind=entry.Kind}
    if item then c.item,c.root = entry.Item,tonumber(call('HGET',item,'root')) end
    if c.kind == 'yellow' then
        c.expires = now+90*day
        if #warnings == 2 then
            c.kind,c.expires,c.triggers = 'auto',now+7*day,warnings
        end
    elseif c.kind == 'red' then
        c.expires = entry.Duration == 0 and forever or now+entry.Duration
        if c.expires <= now or c.expires > forever then return '!Invalid duration.' end
    else return '!Invalid card.' end
    local removeSeat = sub == '' and c.kind ~= 'yellow' and planSeat()
    c.id = call('INCR',p..'card-seq')
    call('ZADD',p..'cards:'..name,c.id,c.id)
    call('ZADD',history,c.id,c.id)
    if item then call('HSET',item,'card',c.id) end
    -- Never more than two pending warnings per member and scope.
    for _,old in ipairs(call('ZRANGEBYSCORE',yellow,'-inf',now)) do call('ZREM',yellow,old) end
    if c.kind == 'yellow' then
        call('ZADD',yellow,c.expires,c.id)
    else
        if c.triggers then
            for _,id in ipairs(warnings) do
                local earlier = cardRead(p,id)
                earlier.consumed = c.id
                cardSave(p,earlier)
            end
            call('DEL',yellow)
        end
        call('HSET',user,'blocked:'..sub,c.expires)
        call('ZADD',p..'banned:'..sub,c.id,name)
        if c.expires ~= forever then call('ZADD',p..'card-due',c.expires,c.id) end
        if removeSeat then removeSeat() end
    end
    if c.expires ~= forever then call('ZADD',p..'card-purge',c.expires+keep,c.id) end
    cardSave(p,c)
    notify()
    log(c.kind,c)
    return 'ok'
end

local c = cardRead(p,entry.ID)
if not c or c.sub ~= sub or c.name ~= name then return '!Unknown notice.' end
if op == 'appeal' then
    if c.appeal or c.revoked or (now >= c.time+keep and now >= c.expires) then return '!Appeal unavailable.' end
    c.appeal,c.submitted = entry.Note,now
    call('ZADD',p..'appeals',now,c.id)
    call('ZADD',p..'appeals:'..sub,now,c.id)
    if c.expires ~= forever then call('ZADD',p..'card-purge',math.max(now,c.expires)+keep,c.id) end
    cardSave(p,c)
    return 'ok'
end
if actor == name then return '!Another moderator must review your case.' end
if c.revoked or (c.submitted or 0) ~= entry.Submitted or (c.reviewed or 0) ~= entry.Reviewed then return '!This case changed. Review it again.' end
if c.appeal and c.by == serial and not c.outcome then return '!Another moderator must review the appeal.' end
if op == 'uphold' then
    if not c.appeal or c.outcome then return '!No open appeal.' end
    c.outcome = 'upheld'
elseif op == 'revoke' then
    c.revoked = now
    if c.appeal then c.outcome = 'reversed' end
    call('ZREM',yellow,c.id)
    cardUnblock(p,c)
    -- Undo the escalation while it is active. Restore only the remaining,
    -- still-valid warnings, with their original dates.
    local auto = c.consumed and cardRead(p,c.consumed) or c
    if auto and auto.kind == 'auto' and not auto.cancelled and auto.expires > now then
        cardUnblock(p,auto)
        auto.cancelled = now
        for _,id in ipairs(auto.triggers) do
            local earlier = cardRead(p,id)
            if earlier.id == c.id then earlier = c end
            earlier.consumed = nil
            if not earlier.revoked and earlier.expires > now then call('ZADD',yellow,earlier.expires,id) end
            cardSave(p,earlier)
        end
        if auto.id ~= c.id then
            auto.kind,auto.expires,auto.triggers = 'yellow',auto.time+90*day,nil
            call('ZADD',yellow,auto.expires,auto.id)
            call('ZADD',p..'card-purge',auto.expires+keep,auto.id)
            cardSave(p,auto)
            op = 'rescinded'
        end
    end
    call('ZADD',p..'card-purge',now+keep,c.id)
else return '!Invalid action.' end
c.reply,c.reviewer,c.reviewed = entry.Note,serial,now
cardUnqueue(p,c)
cardSave(p,c)
notify()
log(op,c)
return 'ok'
