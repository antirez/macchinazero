-- Room presence and the message author were checked on the volatile server.
-- The unique vote, debit, decision and deadline must share the site database.
local p,who,op,id,target,source,active,stamp = unpack(ARGV)
local call = redis.call
local clock = call('TIME')
local now = tonumber(clock[1])
local ms = now*1000 + math.floor(clock[2]/1000)
local poll = p..'chat-ballot'
local function banned(user) return call('EXISTS',p..'chat-ban:'..user)==1 end
local function member(user) return call('HGET',p..'u:'..user,'created') and not barred(p,user,'',now) end
local function field(key) return call('HGET',poll,key) end
if not member(who) or banned(who) then return '!Home chat is unavailable.' end
if call('EXISTS',p..'chat-pass:'..who)==0 then return '!Join Home chat before voting.' end
local opening = op=='request-ban'
if opening then
    if call('EXISTS',poll)==1 then return '!A chat vote is already in progress.' end
    if call('EXISTS',p..'chat-start:'..who)==1 then return '!You can start one chat vote every ten minutes.' end
    if call('EXISTS',p..'chat-cooldown:'..target)==1 then return '!There was a recent vote about this member. Try later.' end
else
    if field('id')~=id or field('passed') or tonumber(field('ends'))<=ms then
        return '!This chat vote has closed.'
    end
    target = field('target')
    if tonumber(stamp)>tonumber(field('start')) then return '!You joined after this vote opened.' end
    if field('v:'..who) then return '!You have already voted.' end
end
if who==target then return '!You cannot vote on your own ban.' end
if not member(target) or banned(target) then return '!This member is unavailable in Home chat.' end
if tonumber(call('HGET',p..'u:'..who,'balance') or 0)<1 then return '!You need 1 streetcred to vote.' end
if opening then
    local need = math.max(2,math.floor(tonumber(active)/2)+1)
    call('HSET',poll,'id',id,'target',target,'source',source,'start',stamp,
         'need',need,'ends',ms+120000)
    call('PEXPIREAT',poll,ms+120000)
    call('SET',p..'chat-start:'..who,1,'EX',600)
    call('SET',p..'chat-cooldown:'..target,1,'EX',600)
end
local balance = change(p,now,who,-1,'chat-vote')
call('HSET',poll,'v:'..who,1)
if call('HINCRBY',poll,'yes',1)>=tonumber(field('need')) then
    call('SET',p..'chat-ban:'..target,ms+3600000,'PX',3600000)
    -- Replace the private ballot with a short result for readers on the next poll.
    call('DEL',poll)
    call('HSET',poll,'id',id,'target',target,'passed',1,'ends',ms+8000)
    call('PEXPIREAT',poll,ms+8000)
end
return tostring(balance)
