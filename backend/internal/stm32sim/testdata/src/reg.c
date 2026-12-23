#include "stm32.h"
#include <stdio.h>
#define P(port,p) port, p
static volatile uint32_t ms, up; void SysTick_Handler(void){ ms++; } 
void TIM3_IRQHandler(void){ TIM3->SR=0; up++; }
#ifdef STM32F0
#define TXR TDR
#endif
int _write(int f,char*s,int n){ for(int i=0;i<n;i++){ while(!(USART2->ISR&USART_ISR_TXE)); USART2->TDR=s[i]; } return n; }
static void af(GPIO_TypeDef*g,int p,int a){ g->AFR[p/8]=(g->AFR[p/8]&~(15u<<p%8*4))|a<<p%8*4; g->MODER=(g->MODER&~(3u<<2*p))|2u<<2*p; }
int main(void){
  RCC->CR|=RCC_CR_HSEON; while(!(RCC->CR&RCC_CR_HSERDY)); 
#ifdef STM32F7
  RCC->APB1ENR|=RCC_APB1ENR_PWREN; PWR->CR1|=PWR_CR1_ODEN; while(!(PWR->CSR1&PWR_CSR1_ODRDY)); PWR->CR1|=PWR_CR1_ODSWEN; while(!(PWR->CSR1&PWR_CSR1_ODSWRDY));
  RCC->PLLCFGR=25|432<<6|0<<16|RCC_PLLCFGR_PLLSRC_HSE|9<<24; RCC->CR|=RCC_CR_PLLON; while(!(RCC->CR&RCC_CR_PLLRDY)); FLASH->ACR=7; RCC->CFGR=5<<10|4<<13|RCC_CFGR_SW_PLL; while((RCC->CFGR&RCC_CFGR_SWS)!=RCC_CFGR_SWS_PLL);
  uint32_t core=216000000,t=108000000; RCC->AHB1ENR|=7; SCB_EnableICache(); SCB_EnableDCache();
#else
  RCC->CFGR=RCC_CFGR_PLLMUL6|RCC_CFGR_PLLSRC_HSE_PREDIV; RCC->CR|=RCC_CR_PLLON; while(!(RCC->CR&RCC_CR_PLLRDY)); RCC->CFGR|=RCC_CFGR_SW_PLL; while((RCC->CFGR&RCC_CFGR_SWS)!=RCC_CFGR_SWS_PLL);
  uint32_t core=48000000,t=48000000; RCC->AHBENR|=RCC_AHBENR_GPIOAEN|RCC_AHBENR_GPIOBEN|RCC_AHBENR_GPIOCEN;
#endif
  RCC->APB1ENR|=RCC_APB1ENR_TIM3EN|RCC_APB1ENR_USART2EN; SysTick_Config(core/1000);
#ifdef STM32F0
  af(GPIOA,2,1); af(GPIOA,6,1);
#else
  af(GPIOA,2,7); af(GPIOA,6,2);
#endif
  USART2->BRR=t/115200; USART2->CR1=USART_CR1_TE|USART_CR1_UE; while(!(USART2->ISR&USART_ISR_TEACK));
  TIM3->PSC=t/1000000-1; TIM3->ARR=499; TIM3->CCR1=125; TIM3->CCMR1=6<<4; TIM3->CCER=1; TIM3->DIER=1; NVIC_EnableIRQ(TIM3_IRQn); TIM3->CR1=0x81;
  GPIOC->MODER|=1<<26; GPIOC->BSRR=1<<13; GPIOC->BSRR=1u<<29;
  uint32_t m=ms,u=up; while(ms-m<100); double d=1; for(int i=1;i<20;i++) d*=1.0+1.0/i; printf("100ms %lu updates, d=%d\r\n",up-u,(int)(d*1000));
  GPIOB->MODER|=1<<24; GPIOB->ODR=1<<12; int in=GPIOB->IDR>>12&1; GPIOB->ODR=0; printf("idr %d\r\n",in);
  __disable_irq(); while(1);
}
