-- One short-lived waiting place, then one match per player. Joining is free.
-- The waiting browser must check back after pairing before either player pays.
local p,op,who,id,now,price,initial,version,result,share = unpack(ARGV)
local call = redis.call
local base = p..'miniere:1:'
local queue = base..'waiting'
local function seat(name) return base..'seat:'..name end
local function room(key) return base..'game:'..key end
local function canPay(name)
    return tonumber(call('HGET',p..'u:'..name,'balance') or 0) >= tonumber(price)
end
local function bind(key,a,b,seconds)
    call('EXPIRE',room(key),seconds)
    call('SET',seat(a),key,'EX',seconds)
    if b ~= '' then call('SET',seat(b),key,'EX',seconds) end
end

local current = call('GET',seat(who))
local waiting = call('GET',queue)
if not current then
    if op=='join' or op=='practice' then
        if op=='join' and not canPay(who) then return {'!You need '..price..' streetcred to play.'} end
        -- A retry of a delayed submit cannot buy a second game.
        if not call('SET',base..'used:'..id,1,'EX',1860,'NX') then return {'!This entry has expired. Reload to play again.'} end
        if op=='practice' then
            current=id
            call('HSET',room(id),'a',who,'b','','rev',0,'state',initial)
            bind(id,who,'',900)
        else
            local other = waiting and call('GET',seat(waiting))
            if other and canPay(waiting) then
                current=other
                call('DEL',queue)
                call('HSET',room(other),'a',waiting,'b',who,'rev',-1)
                bind(other,waiting,who,8)
            else
                if other then call('DEL',seat(waiting)) end
                call('SET',queue,who,'EX',8)
                call('SET',seat(who),id,'EX',8)
                return {'waiting',id}
            end
        end
    else
        return {'lobby'}
    end
end
if call('GET',queue)==who then
    if current==id and op=='cancel' then
        call('DEL',queue,seat(who))
        return {'lobby'}
    end
    if current==id and (op=='poll' or op=='ready') then
        call('EXPIRE',queue,8)
        call('EXPIRE',seat(who),8)
    end
    return {'waiting',current}
end

local key=room(current)
local a,b,rev,state=unpack(call('HMGET',key,'a','b','rev','state'))
if not a or (a~=who and b~=who) then return {'lobby'} end
if rev=='-1' then
    if current==id and op=='cancel' then
        call('DEL',key,seat(a),seat(b))
        return {'lobby'}
    end
    -- Let both browsers announce the rival before the first player confirms.
    if current~=id or op~='ready' or a~=who then return {'waiting',current,'paired'} end
    if not canPay(a) or not canPay(b) then
        call('DEL',key,seat(a),seat(b))
        return {'!Match cancelled. Both players need '..price..' streetcred.'}
    end
    -- Generate a map only once a pair is ready, not on each heartbeat.
    if initial=='' then return {'start',current} end
    -- This is the only transition out of a provisional match. Redis serializes
    -- it with cancellations, other tabs and all other streetcred spending.
    change(p,tonumber(now),a,-tonumber(price),'miniere')
    change(p,tonumber(now),b,-tonumber(price),'miniere')
    rev,state='0',initial
    call('HSET',key,'rev',rev,'state',state)
    bind(current,a,b,900)
elseif op=='save' and current==id and rev==version and not call('HGET',key,'done') then
    -- Compare and swap the complete turn. A concurrent timeout or a repeated
    -- fire request just reads back the winning state.
    rev=tostring(tonumber(rev)+1)
    state=initial
    call('HSET',key,'rev',rev,'state',state)
    if result~='' then
        -- Settle once, inside the winning turn's compare-and-swap. This is
        -- a transfer from paid entries, never a reward minted by practice.
        call('HSET',key,'done',1)
        if b~='' then
            local function pay(name,amount)
                -- Never recreate an account retired during play.
                if call('HEXISTS',p..'u:'..name,'balance')==1 then
                    change(p,tonumber(now),name,amount,'miniere-prize')
                end
            end
            if result=='-1' then
                pay(a,tonumber(share))
                pay(b,tonumber(share))
            else
                pay(result=='0' and a or b,2*tonumber(share))
            end
        end
    end
    bind(current,a,b,result~='' and 90 or 900)
elseif op=='dismiss' and current==id and call('HGET',key,'done') then
    call('DEL',seat(who))
    return {'lobby'}
end
return {'play',current,a,b,rev,state}
