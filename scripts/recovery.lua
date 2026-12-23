-- Only the bot worker can issue codes. Redis holds keyed digests of the chat
-- ID and code. Neither a Telegram username nor a phone number is used.
local p, op, who, proof, value, binding = unpack(ARGV)
local call = redis.call
local function account(name) return p..'u:'..name end
local function owner(chat) return p..'tg:owner:'..chat end
local invalid = '!Invalid or expired code. Request a new one in Telegram.'

if op == 'begin' then
    if not call('HGET',account(who),'created') then return '!Unknown member.' end
    if call('HEXISTS',account(who),'telegram') == 1 then return '!Already linked.' end
    -- Replace any previous invitation. A stolen link alone cannot bind a chat.
    local previous = call('GET',p..'tg:invite:'..who)
    if previous then call('DEL',p..'tg:start:'..previous) end
    call('DEL',p..'tg:pair:'..who)
    call('SET',p..'tg:invite:'..who,proof,'EX',600)
    call('SET',p..'tg:start:'..proof,who..':'..binding,'EX',600)
    return 'ok'
end

if op == 'pair' or op == 'recover' then
    -- who is the pseudonymous chat identifier on the bot side.
    local name, session
    if op == 'pair' then
        local invite = call('GETDEL',p..'tg:start:'..value)
        if call('EXISTS',owner(who)) == 1 then return 'linked' end
        if not invite then return 'invalid' end
        name,session = string.match(invite,'^([a-z0-9_]+):(.+)$')
        if not name or call('HEXISTS',account(name),'telegram') == 1 then return 'invalid' end
    else
        name = call('GET',owner(who))
        if not name or call('HGET',account(name),'telegram') ~= who then return 'invalid' end
        local cooldown = p..'tg:cool:'..who
        if not call('SET',cooldown,1,'NX','EX',60) then
            return 'wait:'..math.max(1,math.min(60,call('TTL',cooldown)+1))
        end
    end
    local challenge = p..'tg:'..op..':'..name
    call('HSET',challenge,'chat',who,'code',proof,'tries',0,'session',session or '')
    call('EXPIRE',challenge,300)
    return 'sent'
end

local user = account(who)
-- The operator can separately opt in to outbound alerts. Never accept
-- a destination supplied in the message or infer one from a username.
local alerts = p..'backup:chat:'..who
if op == 'alerts' then
    if call('HGET',user,'telegram') ~= proof or call('GET',owner(proof)) ~= who then
        return 'invalid'
    end
    -- The verified owner can still withdraw consent after demotion.
    if value == '' then
        call('DEL',alerts)
    elseif siteAdmin(user) then
        call('SET',alerts,value)
    else
        return 'invalid'
    end
    return 'ok'
end
if op == 'unlink' then
    if call('HGET',user,'key') ~= proof then return '!Incorrect access key.' end
    local chat = call('HGET',user,'telegram')
    if chat then call('DEL',owner(chat)) end
    call('HDEL',user,'telegram')
    call('DEL',p..'tg:pair:'..who,p..'tg:recover:'..who,alerts)
    return 'ok'
end

-- Pairing has a short numeric code and a session-bound attempt budget.
-- Reset codes are long random secrets. Only success or expiry spends one.
local pair = op == 'confirm'
if not pair and op ~= 'reset' and op ~= 'verify' then return invalid end
local challenge = p..(pair and 'tg:pair:' or 'tg:recover:')..who
local expected = call('HGET',challenge,'code')
if not expected then return invalid end
if pair and (call('HGET',challenge,'session') ~= binding or call('HGET',user,'key') ~= value) then
    return invalid
end
if proof ~= expected then
    if pair and call('HINCRBY',challenge,'tries',1) >= 5 then call('DEL',challenge) end
    return invalid
end
local chat = call('HGET',challenge,'chat')
if pair then
    if call('EXISTS',owner(chat)) == 1 or call('HEXISTS',user,'telegram') == 1 then return invalid end
    call('SET',owner(chat),who)
    call('HSET',user,'telegram',chat)
else
    if call('HGET',user,'telegram') ~= chat or call('GET',owner(chat)) ~= who then return invalid end
    -- Preview does not consume the code or extend its original lifetime.
    if op == 'verify' then return 'ok' end
    cancelInvitation(p,who)
    call('HSET',user,'key',value)
    revokeSessions(p,who)
    revokePasskeys(p,who)
end
call('DEL',challenge)
return 'ok'
