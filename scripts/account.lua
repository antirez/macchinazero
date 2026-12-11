local p, op, now, name = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4]
local call = redis.call
local key = p..'u:'..name
local function field(f) return call('HGET',key,f) end

if op == 'register' or op == 'founder' then
    local reserved = ARGV[10]
    if op == 'founder' then reserved = ARGV[6] end
    if not reserved and call('ZCARD',p..'retired') > 0 then return '!Missing name check.' end
    if call('EXISTS',key) == 1 or (reserved and call('ZSCORE',p..'retired',reserved)) then
        return '!That username is taken.'
    end
    if op == 'register' then
        -- Count successful creations across workers. The network identifier
        -- is a keyed, hourly digest, never an address or an account attribute.
        local hour = math.floor(now/3600)
        local net = p..'joins:'..hour..':'..ARGV[7]
        local count = tonumber(call('GET',net) or 0)
        if count >= 8 then
            return '!This network reached its signup limit. Try again next hour.'
        end
        -- Reprice at commit, including already solved or pre-fetched tickets.
        local minimum = count >= 3 and 192 or 96
        if (tonumber(ARGV[9]) or 0) < minimum then
            return '!This network is busy. Restart signup for a harder puzzle and a new key.'
        end
        -- Both the proof and the subsequent save-key confirmation can
        -- live for 15 minutes. Cover even the last second of both windows.
        if not call('SET',p..'signup:'..ARGV[6],1,'NX','EX',1801) then return '!This proof was already used.' end
        -- A retired name must never inherit its previous owner's history.
        call('DEL',p..'ledger:'..name)
        call('INCR',net)
        call('EXPIRE',net,3600)
        -- Claim a welcome gift only after all signup checks pass. Redis
        -- serializes the last place with competing registrations.
        local gifts = p..'welcome:count'
        -- Keep only the three latest grants per network. The member
        -- is a sequence number, so grants in the same second are distinct
        -- without recording which accounts received them.
        local recent = p..'welcome:net:'..ARGV[8]
        if tonumber(call('GET',gifts) or 0) < 1000 and
            #call('ZRANGEBYSCORE',recent,'('..(now-86400),'+inf') < 3 then
            local serial = call('INCR',gifts)
            call('ZADD',recent,now,serial)
            call('ZREMRANGEBYRANK',recent,0,-4)
            call('EXPIRE',recent,86400)
            change(p,now,name,42,'welcome')
            call('HSET',key,'welcome',42,'welcome_pending',1)
        else
            call('HSET',key,'balance',0)
        end
    else
        call('DEL',p..'ledger:'..name)
        change(p,now,name,4096,'founder')
        call('HSET',key,'mod',1,'founder',1)
    end
    local serial = call('INCR',p..'member-seq')
    call('ZADD',p..'members',serial,name)
    call('HSET',key,'created',now,'key',ARGV[5],'next',now+600,'serial',serial)
    return 'ok'
end

local created = field('created')
if not created then return '!Sign in first.' end
local balance = tonumber(field('balance'))
-- Reading rewards stop at this balance. Other sources can still add credit.
-- A refundable proposal cannot be used to mine past the limit.
local held = tonumber(field('held') or 0)
local miningLimit = 100
local miningReward = 5
local founder = field('founder') == '1'
if op == 'links' then
    call('HSET',key,'headline',ARGV[5],'tab',ARGV[6])
elseif op == 'rotate' then
    if field('key') ~= ARGV[5] then return '!Your access key changed. Sign in again.' end
    call('HSET',key,'key',ARGV[6])
    revokeSessions(p,name)
    call('DEL',p..'tg:recover:'..name,p..'tg:pair:'..name)
elseif op == 'reading' then
    -- Count time only between nearby signals. Parallel tabs share one clock.
    -- Neither a long absence nor a burst of requests adds reading time.
    if balance + held >= miningLimit then return 'full' end
    local last = tonumber(field('last') or now)
    local elapsed = now - last
    local seconds = tonumber(field('reading') or 0)
    if elapsed > 0 and elapsed <= 45 then seconds = math.min(600,seconds+elapsed) end
    if elapsed >= 0 then call('HSET',key,'last',now,'reading',seconds) end
    if seconds < 600 or now < tonumber(field('next')) then return 'wait' end
    local issued = tonumber(field('issued') or 0)
    if now - issued < 600 then return 'wait' end
    call('HSET',key,'issued',now)
    return 'ready'
elseif op == 'visit' then
    local stamp = tonumber(ARGV[5])
    -- A vote refund or transfer may have arrived while the browser worked.
    if balance + held >= miningLimit or stamp ~= tonumber(field('issued')) or stamp < tonumber(field('next')) then
        return '!This reading credit is no longer available.'
    end
    -- Read-only accounts replenish progressively more slowly.
    local inactive = now - tonumber(field('active') or created)
    local pause = 600 * 2^math.min(7,math.floor(inactive/86400))
    -- Report the actual award. The balance in a browser tab can be stale.
    local earned = math.min(miningReward, miningLimit - held - balance)
    call('HSET',key,'next',now+pause,'reading',0,'last',now)
    return change(p,now,name,earned,'mined')..':'..earned
elseif op == 'pass' then
    if balance < 12 then return '!A pass costs 12 streetcred.' end
    if not call('SET',p..'pass:'..name,1,'NX','EXAT',(math.floor(now/86400)+7)*86400) then return '!One pass is available every seven days.' end
    change(p,now,name,-12,'pass')
elseif op == 'send' then
    local recipient, amount, nonce = ARGV[5], tonumber(ARGV[6]), ARGV[7]
    if not founder then return '!Only founders can send streetcred.' end
    local to = p..'u:'..recipient
    if recipient == name or call('EXISTS',to) == 0 then return '!Choose another member.' end
    if amount < 2 or amount > balance or amount ~= math.floor(amount) then return '!Check the amount and your balance.' end
    local net = amount - math.ceil(amount/10)
    local cap = call('HGET',to,'founder') == '1' and 4096 or 255
    if tonumber(call('HGET',to,'balance')) + tonumber(call('HGET',to,'held') or 0) + net > cap then return '!This would exceed their balance limit.' end
    if not call('SET',p..'sent:'..nonce,1,'NX','EX',3600) then return '!Already sent.' end
    change(p,now,name,-amount,'sent',recipient)
    change(p,now,recipient,net,'received',name)
    return tostring(net)
else
    return '!Unknown operation.'
end
return 'ok'
