-- The ticket is derived from the sender and a random client nonce.
-- Never persist the message, its ID or the client nonce on the site.
local p,name,op,ticket = unpack(ARGV)
local call = redis.call
local clock = call('TIME')
local now = tonumber(clock[1])
local account = p..'u:'..name
if not call('HGET',account,'created') or barred(p,name,'',now)
   or call('EXISTS',p..'chat-ban:'..name)==1 then return '!Home chat is unavailable.' end
local balance = tonumber(call('HGET',account,'balance') or 0)
-- One fixed window per account, shared across devices. A retry or a second
-- tab cannot charge twice, extend the window, or renew it on a read.
local pass = p..'chat-pass:'..name
local active = call('EXISTS',pass)==1
if op=='join' then
    if active then return tostring(balance) end
    if balance < chatPassCost then return '!You need '..chatPassCost..' streetcred to join. You can still read for free.' end
    local duration = 8*60*60*1000
    call('SET',pass,now*1000+math.floor(clock[2]/1000)+duration,'PX',duration)
    return tostring(change(p,now,name,-chatPassCost,'chat-pass'))
end
if not active then return '!Your chat pass expired. Join again to send your message.' end
local receipt = p..'chat-paid:'..ticket
if call('EXISTS',receipt)==1 then return tostring(balance) end
if balance < 3 then return '!Long messages cost 3 streetcred. Shorten your message to send it for free.' end
call('SET',receipt,1,'EX',3600)
return tostring(change(p,now,name,-3,'chat-long'))
