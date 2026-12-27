-- History counts only messages. The shorter-lived update feed also carries
-- reactions and removals. Neither stream contains text or member names.
local p,op,who,cursor,id,value,refs = unpack(ARGV)
local call = redis.call
local clock = call('TIME')
local now = clock[1]*1000 + math.floor(clock[2]/1000)
local history,stream = p..'history', p..'updates'
local readers,participants = p..'readers', p..'participants'
local capacity = 1000
-- Import only IDs on the first request after switching from timed history.
-- The old hashes keep their original one-hour deadlines. The old stream
-- expires by itself. A new message always gets a fresh, untimed hash.
if call('EXISTS',history)==0 and call('EXISTS',p..'events')==1 then
    local old = call('XREVRANGE',p..'events','+','-','COUNT',4096)
    local ids = {}
    for _,e in ipairs(old) do
        if e[2][1]=='msg' and call('EXISTS',p..e[1])==1 then
            ids[#ids+1]=e[1]
            if #ids==capacity then break end
        end
    end
    for i=#ids,1,-1 do call('XADD',history,ids[i],'legacy',now) end
end
local function trim()
    call('ZREMRANGEBYSCORE',participants,'-inf',now)
    local head = call('XRANGE',history,'-','+','COUNT',1)[1]
    if head and head[2][1]=='legacy' then
        local cutoff = math.min(now-3600000+1,tonumber(head[2][2]))
        call('XTRIM',history,'MINID',tostring(cutoff)..'-0')
    end
    call('ZREMRANGEBYSCORE',readers,'-inf',now-45000)
end
if op == 'trim' then trim(); return call('EXISTS',p..'active') end
-- Keep room membership on this server. A continuous visit has one arrival
-- time even across tabs. A vote needs a current heartbeat, never a roster scan.
local arrival = p..'arrival:'..who
local function stamp() return clock[1]..string.format('%06d',clock[2]) end
if op=='request-ban' or op=='support-ban' then
    call('ZREMRANGEBYSCORE',participants,'-inf',now)
    local since = call('GET',arrival)
    if not since or not call('ZSCORE',participants,who) then return {'inactive'} end
    if op=='support-ban' then return {'ok',since} end
    local target = call('HGET',p..id,'author')
    if not target then return {'gone'} end
    local active = call('ZCARD',participants)
    if active < 2 or (active==2 and call('ZSCORE',participants,target)) then return {'small'} end
    return {'ok',stamp(),target,tostring(active)}
end
-- A free action can cross the expiry boundary while waiting for the
-- room. Paid sends have already committed the debit under a valid pass.
local pass = tonumber(ARGV[10]) or 0
if (op=='send' or op=='react') and pass<=now then return {'expired'} end
local function append(kind,target)
    return call('XADD',stream,'MAXLEN',4096,'*',kind,target)
end
local function allowed(kind,burst,interval)
    local key = p..kind..':'..who
    local nextAt = math.max(now,tonumber(call('GET',key) or 0))
    if nextAt > now+(burst-1)*interval then return false end
    call('SET',key,nextAt+interval,'PX',burst*interval)
    return true
end
-- Keep only pointers to existing messages by the specified speaker. Recheck
-- them on history reads. The quoted text never travels with the reply.
local function references(list)
    if not list then return false end
    local kept = {}
    for pair,name,target in string.gmatch(list,'(([a-z0-9_]+)%.%d+=(%d+%-%d+))') do
        if call('HGET',p..target,'author') == name then kept[#kept+1]=pair end
    end
    return table.concat(kept,',')
end
-- Reserve one rate-limited send on the room before charging on the site.
-- Concurrent submissions with the same nonce share one ticket and append once.
if op=='prepare' or op=='paid' then
    local key = p..'send:'..who..':'..id
    local state = call('GET',key)
    if op=='prepare' then
        if state then return state end
        if not allowed('say',4,2500) then return 'slow' end
        call('SET',key,'ready','EX',2)
        return 'ready'
    end
    if state=='sent' then op='read' end
end
-- A retry of an uploaded picture must not create another copy.
local upload = ARGV[11] and p..'upload:'..who..':'..id
if op=='send' and upload and call('EXISTS',upload)==1 then op='read' end
if op == 'send' or op == 'paid' then
    if op=='send' and not allowed('say',4,2500) then return {'slow'} end
    local links = references(refs)
    local mid = append('msg','')
    local msg = p..mid
    call('HSET',msg,'author',who,'text',value)
    if upload then
        call('HSET',msg,'width',ARGV[11],'height',ARGV[12],'image',ARGV[13],'thumb',ARGV[14])
        if ARGV[15]=='1' then call('HSET',msg,'sensitive',1) end
        if op=='send' then call('SET',upload,1,'EX',3600) end
    end
    if links and links~='' then call('HSET',msg,'refs',links) end
    local oldest = call('XRANGE',history,'-','+','COUNT',1)[1]
    call('XADD',history,mid,'msg','')
    if call('XTRIM',history,'MAXLEN',capacity)>0 then call('DEL',p..oldest[1]) end
    if op=='paid' then call('SET',p..'send:'..who..':'..id,'sent','EX',3600) end
    call('SET',p..'active',1,'EX',300)
elseif op == 'react' or op == 'remove' then
    local msg = p..id
    if not call('HGET',msg,'author') then return {'gone'} end
    if op == 'remove' then
        -- Distinguish a moderator removal from expiry without retaining a byline.
        local entry = call('XRANGE',history,id,id)[1]
        call('DEL',msg)
        if entry then
            call('HSET',msg,'removed',1)
            if entry[2][1]=='legacy' then
                call('PEXPIREAT',msg,tonumber(string.match(id,'^%d+'))+3600000)
            end
        end
    else
        if not allowed('react',8,750) then return {'slow'} end
        local field = 'by:'..who
        local old = call('HGET',msg,field)
        if old then call('HINCRBY',msg,old,-1) end
        if value == '' then
            call('HDEL',msg,field)
        else
            call('HSET',msg,field,value)
            call('HINCRBY',msg,value,1)
        end
    end
    append('change',id)
end
-- After a successful vote, drop the target's pulse immediately.
if ARGV[9] and ARGV[9]~='' then
    call('ZADD',readers,'XX',0,ARGV[9])
    call('ZREMRANGEBYSCORE',readers,'-inf',0)
    call('ZADD',participants,'XX',0,ARGV[9])
    call('ZREMRANGEBYSCORE',participants,'-inf',0)
    call('DEL',p..'arrival:'..ARGV[9])
end
-- A reader counts once across tabs and devices. History downloads need no pulse.
if op ~= 'older' then
    local seen = tonumber(call('ZSCORE',readers,who) or 0)
    if seen < now-10000 then
        call('ZREMRANGEBYSCORE',readers,'-inf',now-45000)
        call('ZADD',readers,now,who)
        call('EXPIRE',readers,45)
    end
    -- Count all readers in the header, but only current participants in a
    -- vote. Their heartbeat cannot outlive the paid window on the site.
    if pass > now then
        local deadline = tonumber(call('ZSCORE',participants,who) or 0)
        if deadline < now+35000 and deadline < pass then
            if deadline<=now or call('EXPIRE',arrival,45)==0 then
                call('SET',arrival,stamp(),'EX',45)
            end
            call('ZADD',participants,math.min(pass,now+45000),who)
            call('EXPIRE',participants,45)
        end
    end
end
local since = ARGV[8] and ARGV[8]~='' and call('GET',arrival) or false
local backwards = op == 'older' or cursor == ''
local events,latest,reset = nil,nil,0
local limit = 48
if not backwards then
    -- Include the cursor to detect a client that slept through the entire
    -- change log. Rebuild that view so it cannot retain removed messages.
    events = call('XRANGE',stream,cursor,'+','COUNT',limit+2)
    if events[1] and events[1][1]==cursor then
        table.remove(events,1)
    elseif cursor~='0-0' then
        -- An open tab may still be polling with the old stream's last
        -- ID. Move it to the new feed without replaying a history page.
        if call('XRANGE',p..'events',cursor,cursor,'COUNT',1)[1] then
            cursor='0-0'
        else
            backwards,reset,cursor = true,1,''
        end
    end
end
if backwards then
    events = call('XREVRANGE',history,cursor=='' and '+' or '('..cursor,'-','COUNT',limit+1)
    latest = call('XREVRANGE',stream,'+','-','COUNT',1)[1]
end
local oldest = call('XRANGE',history,'-','+','COUNT',1)[1]
local rows, seen = {},{}
for i=1,math.min(#events,limit) do
    local e = events[i]
    local changed = e[2][1]=='change'
    local mid = changed and e[2][2] or e[1]
    if not seen[mid] and not (backwards and changed) then
        seen[mid] = true
        local data = call('HMGET',p..mid,'author','text','by:'..who,'love','fun','insightful','thanks','wtf','sad','refs','removed','width','height','sensitive')
        data[10] = not changed and references(data[10]) or false
        -- Expired or evicted messages have no marker.
        if data[1] or data[11] or changed then
            rows[#rows+1] = {mid,changed and 1 or 0,unpack(data)}
        end
    end
end
local last = events[math.min(#events,limit)]
return {'ok',now,call('ZCARD',readers),last and last[1] or cursor,
        latest and latest[1] or '0-0',#events>limit and 1 or 0,rows,since,
        oldest and oldest[1] or '',reset}
