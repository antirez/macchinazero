-- The ticket is derived from the sender and a random client nonce.
-- Never persist the message, its ID or the client nonce on the site.
local p,name,ticket = unpack(ARGV)
local call = redis.call
local now = tonumber(call('TIME')[1])
local account = p..'u:'..name
if not call('HGET',account,'created') or barred(p,name,'',now)
   or call('EXISTS',p..'chat-ban:'..name)==1 then return '!Home chat is unavailable.' end
local balance = tonumber(call('HGET',account,'balance') or 0)
local receipt = p..'chat-paid:'..ticket
if call('EXISTS',receipt)==1 then return tostring(balance) end
if balance < 3 then return '!Long messages cost 3 streetcred. Shorten your message to send it for free.' end
call('SET',receipt,1,'EX',3600)
return tostring(change(p,now,name,-3,'chat-long'))
