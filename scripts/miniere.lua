-- One seat per account across practice and every queue. A seat is only
-- charged in the same Redis operation that commits a complete roster.
local p,op,who,id,now,price,initial,version,result,share,size,order,out = unpack(ARGV)
local call = redis.call
local base = p..'miniere:1:'
local queue = base..'waiting'
local function seat(name) return base..'seat:'..name end
local function room(key) return base..'game:'..key end
local function canPay(name)
    return not barred(p,name,'',now) and tonumber(call('HGET',p..'u:'..name,'balance') or 0) >= tonumber(price)
end
local function roster(names)
    local players={}
    for name in string.gmatch(names,'[^,]+') do players[#players+1]=name end
    return players
end

local waiting = call('GET',queue)
-- Full rooms awaiting confirmations have already left the queue.
local function occupancy(n)
    if n=='2' then
        return waiting and call('GET',seat(waiting)) and canPay(waiting) and 1 or 0
    end
    local game=call('GET',queue..':'..n)
    local members=game and call('HGET',room(game),'names')
    local count=0
    if members then
        for _,member in ipairs(roster(members)) do
            if call('GET',seat(member))==game and canPay(member) then count=count+1 end
        end
    end
    return count
end
if op=='queues' then return {occupancy('2'),occupancy('4'),occupancy('8')} end

local enforcing = op=='enforce' or (op=='save' and tonumber(ARGV[21] or 0)>0)
if not enforcing and barred(p,who,'',now) then return {restriction} end
local current = call('GET',seat(who))
if not current then
    -- Check the requested queue in the same operation as taking a seat.
    -- Never start an empty room from a stale Join button.
    if op=='join-open' then
        if occupancy(size)==0 then return {'lobby'} end
        op='join'
    end
    if op~='join' and op~='practice' then return {'lobby'} end
    if op=='join' and not canPay(who) then return {'!You need '..price..' streetcred to play.'} end
    if not call('SET',base..'used:'..id,1,'EX',1860,'NX') then return {'!This entry has expired. Reload to play again.'} end
    if op=='practice' then
        current=id
        call('HSET',room(id),'a',who,'b','','rev',0,'state',initial)
        call('EXPIRE',room(id),900)
        call('SET',seat(who),id,'EX',900)
    elseif size=='4' or size=='8' then
        -- A single filling room per size. Full rooms confirm independently
        -- while the next group starts filling. Names cannot contain commas.
        local line=queue..':'..size
        current=call('GET',line) or id
        local key=room(current)
        -- A returning player may still be listed after their own heartbeat
        -- expired while another player kept the room alive.
        local members={}
        for _,name in ipairs(roster(call('HGET',key,'names') or '')) do
            if name~=who then members[#members+1]=name end
        end
        members[#members+1]=who
        call('HSET',key,'names',table.concat(members,','),'size',size,'rev',-1)
        call('SET',seat(who),current,'EX',8)
        call('SET',line,current,'EX',8)
    else
        -- Keep the original two-seat protocol for duels already in flight.
        local other = waiting and call('GET',seat(waiting))
        if other and canPay(waiting) then
            current=other
            call('DEL',queue)
            call('HSET',room(other),'a',waiting,'b',who,'rev',-1)
            call('EXPIRE',room(other),8)
            call('EXPIRE',seat(waiting),8)
            call('SET',seat(who),current,'EX',8)
        else
            if other then call('DEL',seat(waiting)) end
            call('SET',queue,who,'EX',8)
            call('SET',seat(who),id,'EX',8)
            return {'waiting',id,'','2',who}
        end
    end
elseif waiting==who then
    if (current==id and op=='cancel') or not canPay(who) then
        call('DEL',queue,seat(who))
        return {'lobby'}
    end
    if current==id and (op=='poll' or op=='ready') then
        call('EXPIRE',queue,8)
        call('EXPIRE',seat(who),8)
    end
    return {'waiting',current,'','2',who}
end

local key=room(current)
local a,b,rev,state,names,n,done,seq,expires=unpack(call('HMGET',key,'a','b','rev','state','names','size','done','chatSeq','expires'))
if not rev then return {'lobby'} end
local players=names and roster(names) or (b=='' and {a} or {a,b})
local index
for i,name in ipairs(players) do if name==who then index=i end end
if not index then return {'lobby'} end

-- A room has at most eight seats. Use the existing polls and live
-- requests, never another timer or a new key. Reconnecting replaces
-- a negative missed-turn count with the current time, even off turn.
local kicks=tonumber(call('HGET',key,'kicks') or 0)
local online=#players>1 and rev~='-1' and not done
local seen
if online and op~='save' then
    local field='seen:'..(index-1)
    if op=='live' and kicks==0 then
        local last=tonumber(call('HGET',key,field) or 0)
        if current==id and tonumber(now)>=last+2 then call('HSET',key,field,now) end
    else
        seen=call('HMGET',key,'seen:0','seen:1','seen:2','seen:3','seen:4','seen:5','seen:6','seen:7')
        -- A room already playing at rollout has no presence history.
        for i=1,#players do
            if not seen[i] then
                seen[i]=tostring(tonumber(now)-1)
                call('HSET',key,'seen:'..(i-1),seen[i])
            end
        end
        if not enforcing and (current==id or (op=='poll' and id=='')) and tonumber(now)>tonumber(seen[index] or 0) then
            call('HSET',key,field,now)
            seen[index]=now
        end
    end
end

local function bind(seconds)
    expires=tonumber(now)+seconds
    if #players>1 then
        -- Mirror turn ownership on either side of the handoff so the chat
        -- gate never has to decode the terrain or the shot replay.
        call('HSET',key,'actor',ARGV[17],'previous',ARGV[18],'readyAt',ARGV[19],'expires',expires)
        if seq then call('EXPIREAT',base..'chat:'..current,expires) end
    end
    call('EXPIREAT',key,expires)
    for i,name in ipairs(players) do
        -- A former teammate may already be in another match.
        if call('GET',seat(name))==current then
            if bit.band(tonumber(out),bit.lshift(1,i-1))~=0 then
                call('DEL',seat(name))
            else
                call('EXPIREAT',seat(name),expires)
            end
        end
    end
end

if rev=='-1' then
    local cancelled=current==id and op=='cancel'
    if names and not call('HGET',key,'full') then
        local line=queue..':'..n
        -- No stake is held while waiting. A player may have spent it
        -- in another tab. Preserve the other players' places.
        local present={}
        for _,name in ipairs(players) do
            if call('GET',seat(name))==current then
                if (name==who and cancelled) or not canPay(name) then
                    call('DEL',seat(name))
                    if name==who then cancelled=true end
                else
                    present[#present+1]=name
                end
            end
        end
        players=present
        names=table.concat(players,',')
        call('HSET',key,'names',names)
        if #players==0 then
            call('DEL',key)
            if call('GET',line)==current then call('DEL',line) end
        elseif #players==tonumber(n) then
            call('DEL',line)
            call('HSET',key,'full',1)
        end
        if cancelled then return {'lobby'} end
        if #players<tonumber(n) then
            if op=='join' or (current==id and (op=='poll' or op=='ready')) then
                call('EXPIRE',seat(who),8)
                call('EXPIRE',key,8)
                call('EXPIRE',line,8)
            end
            return {'waiting',current,'',n,names}
        end
        call('EXPIRE',key,8)
    end

    local ready=current==id and op=='ready'
    if names and ready then call('HSET',key,'ready:'..who,1) end
    -- Every member of a team game must check back after the last arrival.
    -- Do not let one responsive browser renew another browser's seat.
    for _,name in ipairs(players) do
        if cancelled or call('GET',seat(name))~=current or not canPay(name) then
            for _,member in ipairs(players) do
                if call('GET',seat(member))==current then call('DEL',seat(member)) end
            end
            call('DEL',key)
            if not cancelled and not canPay(name) then return {'!Match cancelled. Everyone needs '..price..' streetcred.'} end
            return {'lobby'}
        end
        if names and not call('HGET',key,'ready:'..name) then ready=false end
    end
    if not ready or (not names and who~=a) then
        return {'waiting',current,'paired',n or '2',names or (a..','..b)}
    end
    if initial=='' then return {'start',current,n or '2'} end
    if redis.acl_check_cmd and not redis.acl_check_cmd('XADD',base..'matches','*','started',now) then
        return {'!Online play is temporarily unavailable.'}
    end
    if names then
        -- Server-generated permutation, alternating gold and blue seats.
        local shuffled={}
        for i in string.gmatch(order,'%d') do shuffled[#shuffled+1]=players[tonumber(i)] end
        if #shuffled~=#players then return {'!Invalid team size.'} end
        players=shuffled
        call('HSET',key,'names',table.concat(players,','))
    end
    local ratings=mineRatings(base,players)
    for _,name in ipairs(players) do change(p,tonumber(now),name,-tonumber(price),'miniere') end
    rev,state='0',initial
    call('HSET',key,'rev',rev,'state',state,'started',now,'ratings',cjson.encode(ratings))
    -- Everyone just checked in for matchmaking. Give their first board
    -- requests time to arrive without counting the queue as a played turn.
    for i=1,#players do call('HSET',key,'seen:'..(i-1),tonumber(now)-1) end
    bind(900)
elseif op=='save' and current==id and rev==version and not done then
    if kicks~=tonumber(ARGV[21] or 0) then return {'retry'} end
    -- Only the winning revision can advance a turn or settle the pool.
    -- Check presence before any writes. A heartbeat changes no board
    -- revision, but must win a race against a stale offline decision.
    local missed=ARGV[20] and ARGV[20]~='' and cjson.decode(ARGV[20])
    if missed then
        for _,entry in ipairs(missed) do
            if tonumber(call('HGET',key,'seen:'..entry[1]) or 0)~=entry[2] then
                return {'retry'}
            end
        end
    end
    if result~='' and #players>1 then
        rateMatch(p,base,key,players,tonumber(result),tonumber(out),ARGV[14],ARGV[15],ARGV[16])
    end
    if missed then
        for _,entry in ipairs(missed) do
            call('HSET',key,'seen:'..entry[1],math.min(entry[2],0)-1)
        end
    end
    if kicks>0 then call('HDEL',key,'kicks'); kicks=0 end
    rev=tostring(tonumber(rev)+1)
    state=initial
    call('HSET',key,'rev',rev,'state',state)
    if result~='' then
        done=true
        call('HSET',key,'done',1)
        if #players>1 then
            for i,name in ipairs(players) do
                if (result=='-1' or (i-1)%2==tonumber(result)) and
                    bit.band(tonumber(out),bit.lshift(1,i-1))==0 and
                    call('HEXISTS',p..'u:'..name,'balance')==1 then
                    change(p,tonumber(now),name,(result=='-1' and 1 or 2)*tonumber(share),'miniere-prize')
                end
            end
        end
    end
    bind(result~='' and (#players>1 and 120 or 90) or 900)
elseif op=='dismiss' and current==id and done then
    call('DEL',seat(who))
    return {'lobby'}
end
-- Rooms already running at upgrade gain the chat gate on their next save.
local chatSeq=expires and (seq or '0') or '-1'
local chatUntil=done and #players>1 and expires or 0
local reply={'play',current,table.concat(players,','),rev,state,done and call('HGET',key,'elo:'..who) or '',chatSeq,tostring(chatUntil),tostring(kicks)}
if seen then
    for i=1,#players do reply[#reply+1]=seen[i] or '0' end
end
return reply
