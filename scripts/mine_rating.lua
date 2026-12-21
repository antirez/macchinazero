-- Seats alternate Gold and Blue. Snapshot both crews before charging.
-- A player can forfeit a seat and finish another game before this one ends.
local function mineRatings(base,players)
    local ratings={}
    for i,name in ipairs(players) do
        ratings[i]=tonumber(redis.call('ZSCORE',base..'elo',name) or 1200)
    end
    return ratings
end

local function rateMatch(p,base,key,players,result,out,reason,turns,seed)
    local call=redis.call
    local started,snapshot=unpack(call('HMGET',key,'started','ratings'))
    -- Older games in progress at rollout have no snapshot.
    local ratings=snapshot and cjson.decode(snapshot) or mineRatings(base,players)
    local diff=0
    for i,r in ipairs(ratings) do diff=diff+(i%2==1 and -r or r) end
    local gold=1/(1+10^(diff/(#players/2)/400))
    local rows,changes={},{}
    for i,name in ipairs(players) do
        local side=(i-1)%2
        local quit=bit.band(out,bit.lshift(1,i-1))~=0
        local score=quit and 0 or result==-1 and 0.5 or result==side and 1 or 0
        local expected=side==0 and gold or 1-gold
        local d=32*(score-expected)
        local delta=d<0 and -math.floor(-d+0.5) or math.floor(d+0.5)
        local user=p..'u:'..name
        local serial=call('HGET',user,'serial')
        rows[i]=table.concat({serial or 0,ratings[i],delta},':')
        if call('HEXISTS',user,'balance')==1 then
            local current=tonumber(call('ZSCORE',base..'elo',name) or 1200)
            changes[i]={current+delta,delta,score==1 and 'mine_w' or score==0 and 'mine_l' or 'mine_d'}
        end
    end
    -- First write of the winning revision. If XADD fails, leave the game
    -- retryable with its stake, revision and ratings untouched.
    call('XADD',base..'matches','*','started',started or 0,'turns',turns,'seed',seed,
        'winner',result,'reason',reason,'out',out,'seats',table.concat(rows,','))
    for i,name in ipairs(players) do
        local rec=changes[i]
        if rec then
            call('ZADD',base..'elo',rec[1],name)
            call('HINCRBY',p..'u:'..name,rec[3],1)
            call('HSET',key,'elo:'..name,cjson.encode({rating=rec[1],delta=rec[2]}))
        end
    end
end
