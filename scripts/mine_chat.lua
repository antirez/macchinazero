-- Authorize both reads and sends at the point of use. Chat never renews
-- a seat, extends a game or increments the board revision.
local p,who,id,now,after,text=unpack(ARGV)
local base=p..'miniere:1:'
local call=redis.call
if call('GET',base..'seat:'..who)~=id then return {'closed'} end
local key=base..'game:'..id
local rev,a,b,names,actor,previous,ready,expires,done,seq=unpack(call('HMGET',key,
    'rev','a','b','names','actor','previous','readyAt','expires','done','chatSeq'))
now=math.max(tonumber(now),tonumber(call('TIME')[1]))
if barred(p,who,'',now) then return {'closed'} end
if not actor or not expires or now>=tonumber(expires) then return {'closed'} end
local players={}
for name in string.gmatch(names or (a..','..b),'[^,]+') do players[#players+1]=name end
local seat
for i,name in ipairs(players) do if name==who then seat=i-1 end end
if not seat or #players<2 then return {'closed'} end
local driver=now<tonumber(ready) and previous or actor
if not done and seat==tonumber(driver) then return {'paused'} end

local chat=base..'chat:'..id
seq=tonumber(seq or 0)
if text~='' then
    -- Three quick messages, then one every three seconds per seat.
    local rate='say:'..seat
    local nextAt=math.max(now,tonumber(call('HGET',key,rate) or 0))
    if nextAt>now+6 then return {'slow'} end
    call('RPUSH',chat,cjson.encode({seat,text}))
    call('EXPIREAT',chat,expires)
    call('LTRIM',chat,-100,-1)
    seq=seq+1
    call('HSET',key,rate,nextAt+3,'chatSeq',seq)
    call('PUBLISH',base..'live:'..id,cjson.encode({tonumber(rev),seq}))
end
local rows,avatars={},{}
after=tonumber(after)
if after<seq then
    rows=call('LRANGE',chat,after-seq,-1)
    if after==0 then
        for i,name in ipairs(players) do
            avatars[i]=call('HGET',p..'u:'..name,'avatar') or ''
        end
    end
end
return {'ok',seq,rows,players,avatars}
