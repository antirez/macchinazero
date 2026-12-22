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
        local net = p..'joins:'..ARGV[7]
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
        call('DEL',p..'transactions:'..name)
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
        if call('ZCARD',p..'site-founders') >= founderLimit then return '!The site founder list is full.' end
        closeElection(p,'')
        call('DEL',p..'ballots:')
        call('DEL',p..'transactions:'..name)
        change(p,now,name,4096,'founder')
        call('HSET',key,'mod',1,'founder',1)
        call('ZADD',p..'site-founders',now,name)
    end
    local serial = call('INCR',p..'member-seq')
    call('ZADD',p..'members',serial,name)
    call('HSET',key,'created',now,'key',ARGV[5],'next',now+600,'serial',serial,'spent',0)
    if op == 'register' then
        call('HSET',key,'comment_choice_v1','accepted-v2','comment_choice_at',now,'passkey_offer',1)
    end
    return 'ok'
end

local created = field('created')
if not created then return '!Sign in first.' end
local balance = tonumber(field('balance'))
local function receipt(updated,amount)
    return table.concat({updated,amount,field('tx'),field('held') or 0},':')
end
-- Evaluate the tier again at payout. Neither a proposal hold nor a vote
-- that can still be undone should move a reader into a higher-paying tier.
local function readingReward()
    local total = balance + tonumber(field('held') or 0)
        + tonumber(call('HGET',p..'voting:'..name,'total') or 0)
    if total < 10 then return 5 end
    if total < 50 then return 2 end
    if total < 100 then return 1 end
    return 0
end
local founder = field('founder') == '1'
if (op == 'reading' or op == 'visit' or op == 'send') and barred(p,name,'',now) then return restriction end
if op == 'accept-comments' then
    if field('key') ~= ARGV[5] then return '!Your access key changed. Sign in again.' end
    if field('comment_choice_v1') ~= 'accepted-v2' then
        call('HSET',key,'comment_choice_v1','accepted-v2','comment_choice_at',now)
    end
elseif op == 'links' then
    call('HSET',key,'headline',ARGV[5],'tab',ARGV[6])
elseif op == 'rotate' then
    if field('key') ~= ARGV[5] then return '!Your access key changed. Sign in again.' end
    if ARGV[7] and not activeSession(p,name,ARGV[7]) then return '!Your form has expired. Reload the page.' end
    if ARGV[8] and field('passkey_version') ~= ARGV[8] then
        return '!Passkey verification failed. Please try again.'
    end
    cancelInvitation(p,name)
    call('HSET',key,'key',ARGV[6])
    revokeSessions(p,name)
    call('DEL',p..'tg:recover:'..name,p..'tg:pair:'..name)
elseif op == 'reading' then
    -- Count time only between nearby signals. Parallel tabs share one clock.
    -- Neither a long absence nor a burst of requests adds reading time.
    if readingReward() == 0 or earnedToday(key) >= dailyLimit then return 'full' end
    local last,seconds,deadline,returning,active =
        unpack(call('HMGET',key,'last','reading','next','returning','active'))
    last,seconds,deadline = tonumber(last),tonumber(seconds or 0),tonumber(deadline)
    local elapsed = now - (last or now)
    if elapsed < 0 then return 'wait' end

    -- Start one wait on return. Keep it until payment, even if the reader
    -- goes away again or leaves while solving the proof.
    if not returning then
        local away = now - math.max(last or tonumber(created),tonumber(active or created))
        if away >= 86400 then
            deadline = now + 600 * 2^math.min(7,math.floor(away/86400))
            call('HSET',key,'next',deadline,'returning',1)
        elseif last and deadline > last-seconds+600 then
            -- Older releases imposed another wait after paying. The last
            -- signal minus banked reading is never earlier than that payout.
            deadline = last-seconds+600
            call('HSET',key,'next',deadline)
        end
    end
    if elapsed <= 45 then seconds = math.min(600,seconds+elapsed) end
    call('HSET',key,'last',now,'reading',seconds)
    if seconds < 600 or now < deadline then return 'wait' end
    -- A page can disappear while solving. Leave the reading time available
    -- to every tab until one of them actually claims the reward.
    return 'ready'
elseif op == 'visit' then
    local stamp = tonumber(ARGV[5])
    local points = readingReward()
    -- The signed issue time must belong to this reading period. Payment
    -- consumes the time and advances 'next' past every outstanding ticket.
    if points == 0 or tonumber(field('reading') or 0) < 600 or stamp < tonumber(field('next')) then
        return '!This reading credit is no longer available.'
    end
    -- Report the actual award. The balance in a browser tab can be stale.
    local updated, earned = award(p,now,name,earnedToday(key),points,'mined')
    if not updated then return '!Daily earning limit reached.' end
    -- Requests can reach Redis out of order. Never move the clock backwards.
    local last = math.max(now,tonumber(field('last') or now))
    call('HSET',key,'next',last+600,'reading',0,'last',last)
    call('HDEL',key,'returning')
    return receipt(updated,earned)
elseif op == 'send' then
    local recipient, amount, nonce = ARGV[5], tonumber(ARGV[6]), ARGV[7]
    if not founder then return '!Only Home founders can send streetcred.' end
    local to = p..'u:'..recipient
    if recipient == name or call('EXISTS',to) == 0 then return '!Choose another member.' end
    if amount < 2 or amount > balance or amount ~= math.floor(amount) then return '!Check the amount and your balance.' end
    local net = amount - math.ceil(amount/10)
    local cap = call('HGET',to,'founder') == '1' and 4096 or 255
    if tonumber(call('HGET',to,'balance')) + tonumber(call('HGET',to,'held') or 0) + net > cap then return '!This would exceed their balance limit.' end
    if not call('SET',p..'sent:'..nonce,1,'NX','EX',3600) then return '!Already sent.' end
    local remaining = change(p,now,name,-amount,'sent',recipient)
    change(p,now,recipient,net,'received',name)
    return receipt(remaining,net)
else
    return '!Unknown operation.'
end
return 'ok'
