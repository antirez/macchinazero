-- Check the current grant and invalidate public pages in the same operation.
local p,actor,now,lang = ARGV[1],ARGV[2],ARGV[3],ARGV[4]
if not siteAdmin(p..'u:'..actor) then return '!Only Home founders can change the site language.' end
if lang ~= 'en' and lang ~= 'it' then return '!Unsupported language.' end
if (redis.call('GET',p..'language') or 'en') ~= lang then
    redis.call('SET',p..'language',lang)
    redis.call('INCR',p..'revision')
    logDecision(p,'',now,actor,'language'..lang,0)
end
return 'ok'
